#!/bin/sh
# Run on a disposable control plane with probe image imported on both nodes.
set -eu
test "$1" = --disposable-cluster
export KUBECONFIG=/etc/kubernetes/admin.conf
ns=ed-p6-qa
k(){ kubectl -n "$ns" "$@"; }
kubectl create namespace "$ns"
k apply -f - <<EOF
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: proof}
spec:
  storageClassName: standard
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: 16Mi}}
---
apiVersion: v1
kind: Service
metadata: {name: proof}
spec:
  selector: {app: proof}
  ports: [{port: 8080}]
---
apiVersion: v1
kind: Pod
metadata: {name: client}
spec:
  nodeSelector: {kubernetes.io/hostname: "$3"}
  tolerations: [{key: node-role.kubernetes.io/control-plane, operator: Exists}]
  containers:
    - name: client
      image: edp6-probe:local
      imagePullPolicy: Never
      command: [/p6probe, client]
EOF
for phase in seed read;do
k apply -f - <<EOF
apiVersion: v1
kind: Pod
metadata: {name: server, labels: {app: proof}}
spec:
  nodeSelector: {kubernetes.io/hostname: "$2"}
  tolerations: [{key: node-role.kubernetes.io/control-plane, operator: Exists}]
  containers:
    - name: server
      image: edp6-probe:local
      imagePullPolicy: Never
      command: [/p6probe, $phase]
      volumeMounts: [{name: disk, mountPath: /data}]
  volumes:
    - name: disk
      persistentVolumeClaim: {claimName: proof}
EOF
k wait --for=condition=Ready pod/client pod/server --timeout=120s
k get pod -o wide
pod=$(k get pod server -o jsonpath='{.status.podIP}')
service=$(k get svc proof -o jsonpath='{.spec.clusterIP}')
i=0
until k exec client -- /p6probe get "$pod" "$service" "proof.$ns.svc.cluster.local";do
 i=$((i+1));test "$i" -lt 12;sleep 2
done
k delete pod server --grace-period=2
done
kubectl delete namespace "$ns" --wait=false

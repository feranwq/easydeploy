#!/usr/bin/env bash
# Root SSH to three disposable Linux systems. Stops test databases and changes roles.
set -euo pipefail
umask 077
[[ $# == 4 && $1 == --disposable-hosts ]] || exit 2
: "${ED_TOOL:?}" "${ED_BUNDLE:?}" "${ED_TRUST:?}" "${ED_KEY:?}" "${ED_KNOWN:?}"
hosts=("" "$2" "$3" "$4")
dir=$(mktemp -d)
echo "Private acceptance state $dir"
cd "$dir"
openssl rand -hex 24 >admin
openssl rand -hex 24 >app
remote(){
 local i=$1;shift
 ssh -o BatchMode=yes -o StrictHostKeyChecking=yes -o IdentitiesOnly=yes -o UserKnownHostsFile="$ED_KNOWN" -i "$ED_KEY" "root@${hosts[i]}" "$@"
}
deploy(){
 mode=$1;count=$2;port=$3
 site=p5${mode}$$
 unit=edmy-$site-data
 base=/opt/$unit
 names="";ids=""
 cat >cluster.yaml <<EOF
apiVersion: easydeploy.io/v1alpha1
kind: Deployment
metadata: {name: $site}
spec:
  connection: {user: root, credentialRef: file:$ED_KEY}
  nodes:
EOF
 for ((i=1;i<=count;i++));do
  fp=$(ssh-keygen -F "${hosts[i]}" -f "$ED_KNOWN" |awk '$2=="ssh-ed25519"{print $2,$3}'|ssh-keygen -lf -|awk 'NR==1{print $2}')
  case $(remote "$i" uname -m) in aarch64) arch=arm64;;x86_64) arch=amd64;;*)exit 1;;esac
  echo "    - {name: n$i, address: ${hosts[i]}, arch: $arch, fingerprint: $fp}" >>cluster.yaml
  names="${names:+$names, }n$i";ids="${ids:+$ids, }n$i: $i"
 done
 cat >>cluster.yaml <<EOF
  components:
    - name: data
      type: mysql
      mode: $mode
      version: "8.4.8"
      nodes: [$names]
      config:
        port: $port
        groupPort: $((port+20000))
        proxyPort: $((port+10000))
        serverIDs: {$ids}
        passwordRef: file:$dir/admin
        appPasswordRef: file:$dir/app
        bufferMiB: 128
        reserveMiB: 128
EOF
 cp cluster.yaml "$mode.yaml"
 approve install
 run install >repeat
 grep -q '"changes":0' repeat
 run verify >"$mode.before"
 proxy 1 "CREATE TABLE app.proof(id INT PRIMARY KEY,v VARCHAR(40)); INSERT INTO app.proof VALUES(1,'offline')"
 for ((i=1;i<=count;i++));do
  for _ in {1..30};do if [[ $(sql "$i" "SELECT v FROM app.proof") == offline ]];then break;fi;sleep 1;done
  [[ $(sql "$i" "SELECT v FROM app.proof") == offline ]]
  sql "$i" 'SELECT @@server_id,@@server_uuid' >"$mode.$i.id"
 done
 echo "$mode offline install and repeat passed"
}
run(){ "$ED_TOOL" plugin "$@" --json --offline --state-dir state --bundle "$ED_BUNDLE" --trust "$ED_TRUST"; }
reject(){
 if run "$@" >error;then echo "unexpected success: $*";exit 1;fi
 cat error
}
approve(){
 run "$@" >preview || { cat preview;exit 1; }
 local digest
 digest=$(sed -n 's/.*"digest":"\([0-9a-f]*\)".*/\1/p' preview)
 [[ ${#digest} == 64 ]]
 run "$@" --approve "$digest" >result || { cat result;exit 1; }
 echo "passed $*"
}
sql(){
 printf '%s\n' "$2"|remote "$1" "cd $base && export LD_LIBRARY_PATH=$base/current/usr/lib64/mysql/private:$base/current/usr/lib64/mysql && current/usr/bin/mysql --defaults-file=$base${3:-}/client.cnf -BNr"
}
proxy(){
 { cat app;printf '%s\n' "$2"; }|remote "$1" "cd $base && read -r pw && export MYSQL_PWD=\$pw LD_LIBRARY_PATH=$base/current/usr/lib64/mysql/private:$base/current/usr/lib64/mysql && current/usr/bin/mysql --no-defaults --ssl-mode=REQUIRED -h127.0.0.1 -P$((port+10000)) -ued_app -BNr"
}
stop(){
 for ((i=1;i<=count;i++));do remote "$i" systemctl stop "$unit-proxy" "$unit";done
}
deploy standalone 1 14306
approve backup --backup single.sql
mv single.sql original
echo broken >single.sql
reject restore --member n1 --backup single.sql
grep -q 'digest mismatch' error
mv original single.sql
approve restore --member n1 --backup single.sql
[[ $(sql 1 'SELECT @@skip_networking,v FROM app.proof' -restore) == $'1\toffline' ]]
remote 1 systemctl stop "$unit-restore"
stop
deploy replication 2 14307
reject switch --member n2
grep -q 'fresh backup' error
sql 2 'STOP REPLICA SQL_THREAD'
reject verify
grep -q 'replication unhealthy' error
sql 2 'START REPLICA SQL_THREAD'
approve backup --backup replica.sql
approve switch --member n2
[[ $(proxy 1 "INSERT INTO app.proof VALUES(2,'switch'); SELECT @@server_id") == 2 ]]
run verify >replication.after
[[ $(sql 1 'SELECT COUNT(*) FROM app.proof') == 2 ]]
stop
deploy mgr 3 14308
sed 's/n2: 2/n2: 1/' cluster.yaml >duplicate.yaml
reject validate -f duplicate.yaml
grep -q 'duplicate server_id' error
approve backup --backup mgr.sql
approve switch --member n2
[[ $(proxy 3 "INSERT INTO app.proof VALUES(2,'switch'); SELECT @@server_id") == 2 ]]
remote 2 systemctl stop "$unit"
for _ in {1..30};do if writer=$(proxy 3 'SELECT @@server_id') && [[ $writer =~ ^[13]$ ]];then break;fi;sleep 1;done
[[ $writer =~ ^[13]$ ]]
proxy 3 "INSERT INTO app.proof VALUES(3,'elected')"
approve rejoin --member n2
[[ $(sql 2 'SELECT COUNT(*) FROM app.proof') == 3 ]]
approve backup --backup elected.sql
approve leave --member n2
approve join --member n2
approve upgrade --target-version 8.4.9
for i in 1 2 3;do
 [[ $(sql "$i" 'SELECT @@version') == 8.4.9* ]]
 sql "$i" 'SELECT @@server_id,@@server_uuid' |cmp - "mgr.$i.id"
 [[ $(sql "$i" 'SELECT COUNT(*) FROM app.proof') == 3 ]]
done
run verify >mgr.after
echo 'P5 acceptance passed. Destroy disposable machines after inspection.'

#!/bin/bash
# Build fixtures with dpkg-deb and rpmbuild. Run install only on disposable hosts.
set -euo pipefail
case ${1:-} in
build)
 mkdir -p deb/DEBIAN deb/usr/share/ed-fixture payload
 echo p4 >deb/usr/share/ed-fixture/marker
 cat >deb/DEBIAN/control <<'EOF'
Package: ed-fixture
Version: 1.0-1
Architecture: all
Maintainer: QA <qa@example.invalid>
Description: disposable offline fixture
EOF
 dpkg-deb --build deb payload/fixture.deb
 cat >fixture.spec <<'EOF'
Name: ed-fixture
Version: 1.0
Release: 1
Summary: disposable offline fixture
License: MIT
BuildArch: noarch
%description
Test only
%install
mkdir -p %{buildroot}/usr/share/ed-fixture
echo p4 >%{buildroot}/usr/share/ed-fixture/marker
%files
/usr/share/ed-fixture/marker
EOF
 rpmbuild --define "_topdir $PWD/rpm" -bb fixture.spec
 cp rpm/RPMS/noarch/*.rpm payload/fixture.rpm
 exit;;
--disposable-host) [[ $EUID == 0 ]];;
*) exit 2;;
esac
tool=${2:?controller path}
if command -v dpkg-query >/dev/null;then kind=deb;else kind=rpm;fi
repos(){
 for d in /etc/apt /etc/dnf /etc/yum.repos.d;do
 if [[ -d $d ]];then find "$d" -type f -exec sha256sum {} +;fi
 done|LC_ALL=C sort
}
repos >before
unit=edfixture.service
test ! -e /etc/systemd/system/$unit
printf '[Service]\nType=oneshot\nRemainAfterExit=yes\nExecStart=/bin/true\n' >/etc/systemd/system/$unit
systemctl daemon-reload
"$tool" bundle keygen key
"$tool" bundle build payload bundle key
cat >cluster.yaml <<EOF
apiVersion: easydeploy.io/v1alpha1
kind: Deployment
metadata: {name: packages}
spec:
  nodes: [{name: self, address: localhost, transport: local}]
  platform:
    - {id: fixture, kind: $kind, name: ed-fixture, version: 1.0-1, artifact: fixture.$kind}
    - {id: start, kind: service, name: $unit}
EOF
if [[ ${3:-} == --firewalld ]];then
 firewall-cmd --zone=public --list-services >services
 echo '    - {id: fw, kind: firewalld, zone: public, source: 192.0.2.23/32, port: 16394, allow: true}' >>cluster.yaml
fi
run(){ "$tool" "$@" --bundle bundle --trust key.pub --state-dir state --json; }
run install >plan
grep -q '"changes":' plan
run install --approve "$(cut -d'"' -f6 plan)"
test "$(cat /usr/share/ed-fixture/marker)" = p4
systemctl is-active "$unit"
run install >repeat
grep -q '"changes":0' repeat
if [[ ${3:-} == --firewalld ]];then
 firewall-cmd --zone=public --list-services|cmp services -
 firewall-cmd --zone=public --list-rich-rules|grep 16394
 firewall-cmd --permanent --zone=public --list-rich-rules|grep 16394
fi
sed 's/version: 1.0-1/version: 2.0-1/' cluster.yaml >other.yaml
if run install -f other.yaml >error;then exit 1;fi
grep -q 'refusing replacement' error
repos >after;cmp before after
echo "$kind offline package and service passed"

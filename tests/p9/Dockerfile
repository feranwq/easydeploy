FROM ubuntu:24.04
ENV container=docker
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends systemd systemd-sysv openssh-server ca-certificates iproute2 iptables conntrack socat ethtool kmod mount procps util-linux curl && \
    rm -f /etc/ssh/ssh_host_* && truncate -s 0 /etc/machine-id && mkdir -p /root/.ssh && chmod 700 /root/.ssh && systemctl enable ssh
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]

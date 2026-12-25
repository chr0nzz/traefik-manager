FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends systemd systemd-sysv dbus python3 python3-venv python3-requests git curl ca-certificates openssl sudo procps \
    && rm -rf /var/lib/apt/lists/* \
    && systemctl mask systemd-logind.service systemd-udevd.service getty.target console-getty.service systemd-networkd-wait-online.service
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]

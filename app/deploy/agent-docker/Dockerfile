# Una "VPS" de prueba: Ubuntu 24.04 con systemd, para instalar el agente de UltraConsole como en una máquina real.
#   docker build -t ultraconsole-vps deploy/agent-docker
#   docker run -d --name uc-vps --hostname vps-prueba --privileged --cgroupns=private \
#     --tmpfs /run --tmpfs /run/lock -p 26565-26575:25565-25575 ultraconsole-vps
FROM ubuntu:24.04

ENV container=docker DEBIAN_FRONTEND=noninteractive
RUN apt-get update \
 && apt-get install -y --no-install-recommends systemd systemd-sysv dbus dbus-user-session libpam-systemd \
      ca-certificates curl sudo procps iproute2 tar unzip \
 && apt-get clean && rm -rf /var/lib/apt/lists/* \
 # Fuera lo que no tiene sentido dentro de un contenedor.
 && rm -f /lib/systemd/system/multi-user.target.wants/* \
          /etc/systemd/system/*.wants/* \
          /lib/systemd/system/local-fs.target.wants/* \
          /lib/systemd/system/sockets.target.wants/*udev* \
          /lib/systemd/system/sockets.target.wants/*initctl* \
          /lib/systemd/system/sysinit.target.wants/systemd-tmpfiles-setup* \
          /lib/systemd/system/systemd-update-utmp* \
 && systemctl enable systemd-logind.service dbus.service 2>/dev/null || true

STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]

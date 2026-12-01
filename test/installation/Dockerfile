# Minimal systemd host for testing install.sh.
FROM docker.io/debian:12

RUN apt-get update && apt-get install -y --no-install-recommends \
        systemd systemd-sysv ca-certificates curl sudo \
    && rm -rf /var/lib/apt/lists/*

RUN useradd -m -s /bin/bash tester \
    && echo 'tester ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/tester \
    && chmod 0440 /etc/sudoers.d/tester

CMD ["/sbin/init"]

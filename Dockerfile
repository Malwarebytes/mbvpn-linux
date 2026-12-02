FROM docker.io/golang:1.27

RUN apt-get update && apt-get install -y \
    curl \
    sudo \
    systemd \
    systemd-sysv \
    dbus \
    wireguard \
    iproute2 \
    iptables \
    net-tools

RUN curl -1sLf 'https://dl.cloudsmith.io/public/task/task/setup.deb.sh' | sudo -E bash

RUN apt-get update && apt-get install -y task

RUN rm -rf /var/lib/apt/lists/*

# Trim systemd down to what a container needs: no consoles, no udev (it would
# act on the host's devices in a privileged container), no first-boot setup.
RUN systemctl mask \
        getty.target \
        console-getty.service \
        systemd-udevd.service \
        systemd-udevd-control.socket \
        systemd-udevd-kernel.socket \
        systemd-firstboot.service \
        systemd-remount-fs.service \
        sys-kernel-config.mount \
        sys-kernel-debug.mount \
        sys-kernel-tracing.mount

# Keep systemd's own boot and shutdown messages off the terminal. They still
# go to the journal (journalctl -b).
RUN mkdir -p /etc/systemd/system.conf.d \
    && printf '[Manager]\nShowStatus=no\nLogTarget=journal\nLogLevel=warning\n' \
        > /etc/systemd/system.conf.d/quiet.conf

# Non-root user that is allowed to talk to the mbvpnd daemon (group "mbvpn").
RUN groupadd --system mbvpn \
    && useradd -m -s /bin/bash -G mbvpn,sudo dev \
    && echo 'dev ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/dev \
    && chmod 0440 /etc/sudoers.d/dev

RUN mkdir -p "/home/dev/go-tmp"

WORKDIR /app

# Tells systemd it runs in a container.
ENV container=docker
ENV GOFLAGS="-buildvcs=false"
ENV USER=dev
ENV GOCACHE=/home/dev/.cache/go-build
ENV GOTMPDIR=/home/dev/go-tmp

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN chown -R dev:dev /go /app /home/dev

# The entrypoint boots systemd as PID 1 (as root) and runs the given command,
# e.g. bash, as the dev user:
#   docker compose run --rm --build mbvpn bash
COPY --chmod=0755 docker/entrypoint.sh /usr/local/sbin/entrypoint.sh
STOPSIGNAL SIGRTMIN+3
ENTRYPOINT ["/usr/local/sbin/entrypoint.sh"]
CMD []

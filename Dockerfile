FROM docker.io/golang:1.27

RUN apt-get update && apt-get install -y \
    curl \
    sudo \
    wireguard \
    iproute2 \
    iptables \
    net-tools

RUN curl -1sLf 'https://dl.cloudsmith.io/public/task/task/setup.deb.sh' | sudo -E bash

RUN apt-get update && apt-get install -y task

RUN rm -rf /var/lib/apt/lists/*

# Non-root user that is allowed to talk to the mbvpnd daemon (group "mbvpn").
RUN groupadd --system mbvpn \
    && useradd -m -s /bin/bash -G mbvpn,sudo dev \
    && echo 'dev ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/dev \
    && chmod 0440 /etc/sudoers.d/dev

WORKDIR /app

ENV GOFLAGS="-buildvcs=false"
ENV USER=dev
ENV GOCACHE=/home/dev/.cache/go-build
ENV PATH="/app:${PATH}"

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN task build-debug

RUN chown -R dev:dev /go /app /home/dev
USER dev

CMD ["sh", "-c", "tail -f /dev/null"]

# Stage 1 - Build static binary
FROM --platform=$BUILDPLATFORM golang:1.27-trixie AS builder

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=docker

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
    go build -trimpath -ldflags "-s -w -X main.Version=${VERSION}" -o /build/rcon ./cmd/gorcon

# Stage 2 - Minimal Debian 13 (Trixie) runtime image
FROM debian:trixie-slim AS runner

LABEL org.opencontainers.image.title="rcon-cli" \
      org.opencontainers.image.description="RCON, Telnet & WebRCON CLI client for game servers" \
      org.opencontainers.image.source="https://github.com/goover-dev/rcon-cli" \
      org.opencontainers.image.authors="gOOvER <info@goover.de>" \
      org.opencontainers.image.licenses="MIT"

RUN apt-get update && \
    apt-get upgrade -y && \
    apt-get install -y --no-install-recommends ca-certificates && \
    apt-get clean && \
    rm -rf /var/lib/apt/lists/* && \
    useradd -r -u 10001 -m -d /home/rcon -s /usr/sbin/nologin rcon

COPY --from=builder /build/rcon /usr/local/bin/rcon
RUN ln -sf /usr/local/bin/rcon /usr/local/bin/rcon-cli && \
    ln -sf /usr/local/bin/rcon /rcon

COPY LICENSE README.md CHANGELOG.md rcon.yaml /home/rcon/
RUN chown -R rcon:rcon /home/rcon

USER rcon
WORKDIR /home/rcon

ENTRYPOINT ["/usr/local/bin/rcon"]

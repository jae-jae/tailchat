# syntax=docker/dockerfile:1

# Cross-compile natively on the build host via TARGETOS/TARGETARCH (no QEMU emulation needed).
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/tailchat-headless ./cmd/tailchat-headless
COPY internal ./internal

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags="-s -w -X tailchat/internal/updater.FallbackVersion=${VERSION}" \
    -o /out/tailchat-headless ./cmd/tailchat-headless

# World-writable /data and /tmp so any container UID works with fresh volumes and SQLite.
RUN mkdir -p /out/data /out/tmp && chmod 777 /out/data && chmod 1777 /out/tmp

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=build /out/tailchat-headless /tailchat-headless
COPY --from=build /out/data /data
COPY --from=build /out/tmp /tmp

VOLUME ["/data"]
WORKDIR /data
ENTRYPOINT ["/tailchat-headless", "-data-dir", "/data"]

# ycode-platform in a container: one binary, two images (README "Install"). CI publishes both to GHCR for
# linux/amd64 and linux/arm64 (.github/workflows/release.yml):
#
#   ghcr.io/yaibest/ycode-platform   the platform (target "platform", the default)
#     docker run -d --name ycode-platform --restart unless-stopped -v ycode-platform:/data \
#         -p 443:443 -p 3478:3478/udp -p 3479:3479/udp -e YCP_DOMAIN=plat.example.com -e YCP_ADMIN=you@example.com IMAGE
#     docker logs ycode-platform        (the first administrator's password, once)
#   behind a TLS proxy: -e YCP_PUBLIC=plat.example.com -e YCP_NO_TLS=1; a test: -e YCP_DEV_TLS=1
#
#   ghcr.io/yaibest/ycode-relay      a relay server that joins a platform (target "relay"): the console's
#     "add relay server" gives its line (YCP_JOIN, YCP_CONTROL, YCP_PUBLIC, YCP_REGION by the environment)
#
#   docker build --target relay -t ycode-relay .      docker build -t ycode-platform .
#
# The pages are web/dist, committed and built in by go build. The binary is cross-compiled on the build machine's
# own platform (no emulation): Go needs only GOOS/GOARCH.
FROM --platform=$BUILDPLATFORM golang:1.24 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /ycode-platform ./cmd/ycode-platform

FROM gcr.io/distroless/static-debian12:nonroot AS relay
ARG VERSION=dev
LABEL org.opencontainers.image.title="ycode-relay" \
      org.opencontainers.image.description="A relay server for a ycode platform (UDP and WebSocket relays)" \
      org.opencontainers.image.source="https://github.com/yaibest/ycode-platform" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /ycode-platform /ycode-platform
COPY LICENSE /LICENSE
EXPOSE 443/tcp 3478/udp
USER root
ENTRYPOINT ["/ycode-platform"]
CMD ["relay", "--dev-tls"]

FROM gcr.io/distroless/static-debian12:nonroot AS platform
ARG VERSION=dev
LABEL org.opencontainers.image.title="ycode-platform" \
      org.opencontainers.image.description="The ycode platform: accounts, signaling and relays for ycode's remote" \
      org.opencontainers.image.source="https://github.com/yaibest/ycode-platform" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.version="${VERSION}"
COPY --from=build /ycode-platform /ycode-platform
COPY LICENSE /LICENSE
VOLUME /data
EXPOSE 443/tcp 3478/udp 3479/udp
USER root
ENTRYPOINT ["/ycode-platform"]
CMD ["serve", "--data", "/data", "--listen", ":443", "--udp", ":3478", "--probe-udp", ":3479"]

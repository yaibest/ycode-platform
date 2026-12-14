# ycode-platform in a container: one binary, its data in /data (README "Install").
#
#   the platform, a certificate of its own (Let's Encrypt on port 443):
#     docker run -d --name ycode-platform --restart unless-stopped -v ycode-platform:/data \
#         -p 443:443 -p 3478:3478/udp -e YCP_DOMAIN=plat.example.com -e YCP_ADMIN=you@example.com IMAGE
#     docker logs ycode-platform        (the first administrator's password, once)
#   behind a TLS proxy: -e YCP_PUBLIC=plat.example.com -e YCP_NO_TLS=1; a test: -e YCP_DEV_TLS=1
#   a relay server: the console's "add relay server" gives its docker line (IMAGE relay, YCP_JOIN ...)
#
# The pages are web/dist, committed and built in by go build.
FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /ycode-platform ./cmd/ycode-platform

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /ycode-platform /ycode-platform
COPY LICENSE /LICENSE
VOLUME /data
EXPOSE 443/tcp 3478/udp
USER root
ENTRYPOINT ["/ycode-platform"]
CMD ["serve", "--data", "/data", "--listen", ":443", "--udp", ":3478"]

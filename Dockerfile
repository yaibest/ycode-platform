# ycode-platform in a container: one binary, its data in /data.
#
#   docker build -t ycode-platform .
#   docker run -d --name ycode-platform -v ycode-platform:/data \
#       -p 443:443/tcp -p 3478:3478/udp ycode-platform \
#       serve --data /data --public platform.example.com --dev-tls
#
# (--public: the name or IPv4 address the hosts and devices reach; the
# first start makes the keys. --cert/--key instead of --dev-tls for a real
# certificate; libnpf does not verify TLS, so --dev-tls is safe for ycode,
# but browsers refuse it: the web pages at / and /admin need a real one.
# The pages are web/dist, committed and built in by go build.)
FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /ycode-platform ./cmd/ycode-platform

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /ycode-platform /ycode-platform
COPY LICENSE /LICENSE
VOLUME /data
EXPOSE 443/tcp 3478/udp
USER root
ENTRYPOINT ["/ycode-platform"]
CMD ["serve", "--data", "/data", "--listen", ":443"]

#!/bin/sh
# A release of ycode-platform (README "Install"): the Linux builds, their SHA256SUMS signed with Ed25519, and the
# install script that knows where they are and the key to check them with.
#
#   deploy/build-release.sh OUT VERSION KEY.pem BASE_URL
#
# KEY.pem: the release key (openssl genpkey -algorithm ed25519 -out KEY.pem; keep it secret, its public half goes
# into install.sh). BASE_URL: where OUT's files will be served (e.g. https://github.com/OWNER/ycode-platform/releases/download/vX.Y.Z).
# Needs Go and OpenSSL 3 (Ed25519 with -rawin).
set -eu
[ $# = 4 ] || { echo "usage: $0 OUT VERSION KEY.pem BASE_URL" >&2; exit 2; }
out=$1; ver=$2; key=$3; base=$4
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$out"
for arch in amd64 arm64; do
    (cd "$root" && GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$ver" -o "$out/ycode-platform-linux-$arch" ./cmd/ycode-platform)
done
(cd "$out" && sha256sum ycode-platform-linux-amd64 ycode-platform-linux-arm64 2>/dev/null || shasum -a 256 ycode-platform-linux-amd64 ycode-platform-linux-arm64) > "$out/SHA256SUMS.tmp"
mv "$out/SHA256SUMS.tmp" "$out/SHA256SUMS"
openssl pkeyutl -sign -inkey "$key" -rawin -in "$out/SHA256SUMS" -out "$out/SHA256SUMS.sig"
pub=$(openssl pkey -in "$key" -pubout | awk '{printf "%s\\n", $0}')
openssl pkeyutl -verify -pubin -inkey /dev/stdin -rawin -in "$out/SHA256SUMS" -sigfile "$out/SHA256SUMS.sig" <<PUB >/dev/null
$(openssl pkey -in "$key" -pubout)
PUB
sed -e "s|^RELEASE_BASE=''|RELEASE_BASE='$base'|" -e "s|^RELEASE_KEY=''|RELEASE_KEY='$pub'|" "$root/deploy/install.sh" > "$out/install.sh"
grep -q "^RELEASE_KEY='-----BEGIN PUBLIC KEY" "$out/install.sh" || { echo "the key did not go into install.sh" >&2; exit 1; }
echo "release $ver in $out: $(ls "$out" | tr '\n' ' ')"

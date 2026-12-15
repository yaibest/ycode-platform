#!/bin/sh
# Installs ycode-platform on Linux as a systemd service: the platform, or a relay server that joins one.
#
#   the platform, a certificate of its own (Let's Encrypt, renewed by itself):
#     curl -fsSL https://RELEASES/install.sh | sudo sh -s -- --domain plat.example.com --admin you@example.com
#   behind a TLS proxy, or with a certificate of yours:
#     ... | sudo sh -s -- --public plat.example.com --no-tls            (the proxy gives https on 443)
#     ... | sudo sh -s -- --public plat.example.com --cert C.pem --key K.pem
#   a relay server (the console's "add relay server" gives this line, from the platform itself):
#     curl -fsSL https://PLATFORM/install.sh | sudo sh -s -- relay --token ID.SECRET
#   again later: the same line upgrades (the data is kept); --uninstall removes the service and the program (not
#   the data in /var/lib/ycode-platform).
#
# Where the program comes from: --base-url (a release: SHA256SUMS signed, checked with the public key below by
# openssl), or the platform this script came from (PLATFORM_BASE: its own build; its HTTPS is the trust). Every
# download is checked against SHA256SUMS. Needs root, systemd, curl, sha256sum (and openssl for a release).
set -eu

PLATFORM_BASE=''              # (set by the platform serving this script)
RELEASE_BASE=''               # (set by deploy/build-release.sh: where its files are)
RELEASE_KEY=''                # (set by deploy/build-release.sh: the Ed25519 public key that signs SHA256SUMS, PEM)

BIN=/usr/local/bin/ycode-platform
DATA=/var/lib/ycode-platform
ETC=/etc/ycode-platform
USER_=ycode-platform

say() { printf '%s\n' "$*"; }
die() { printf 'install: %s\n' "$*" >&2; exit 1; }

mode=platform; domain=''; public=''; cert=''; key=''; notls=0; admin=''; name='ycode platform'
port=443; udp=3478; token=''; control=''; base=''; insecure=0; uninstall=0; region=''; extra=''
while [ $# -gt 0 ]; do
    case "$1" in
        relay) mode=relay ;;
        --domain) domain=$2; shift ;;
        --public) public=$2; shift ;;
        --cert) cert=$2; shift ;;
        --key) key=$2; shift ;;
        --no-tls) notls=1 ;;
        --admin) admin=$2; shift ;;
        --name) name=$2; shift ;;
        --port) port=$2; shift ;;
        --udp-port) udp=$2; shift ;;
        --token) token=$2; shift ;;
        --control) control=$2; shift ;;
        --region) region=$2; shift ;;
        --serve-args) extra=$2; shift ;;   # (more for serve, e.g. "--signup open")
        --base-url) base=$2; shift ;;
        --insecure-http) insecure=1 ;;     # (a test's local server: http is allowed only with this)
        --uninstall) uninstall=1 ;;
        -h|--help) sed -n '2,20p' "$0" 2>/dev/null || true; exit 0 ;;
        *) die "unknown option: $1" ;;
    esac
    shift
done

[ "$(id -u)" = 0 ] || die "run it as root (sudo sh -s -- ...)"
[ "$(uname -s)" = Linux ] || die "Linux only (on other systems use the container)"
command -v systemctl >/dev/null || die "no systemd here (use the container)"
unit=ycode-platform; [ $mode = relay ] && unit=ycode-relay

if [ $uninstall = 1 ]; then
    systemctl disable --now "$unit" 2>/dev/null || true
    rm -f "/etc/systemd/system/$unit.service" "$ETC/$unit.env"
    systemctl daemon-reload
    [ -e /etc/systemd/system/ycode-platform.service ] || [ -e /etc/systemd/system/ycode-relay.service ] || rm -f "$BIN"
    say "removed $unit (the data in $DATA is kept)"
    exit 0
fi

case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) die "no build for $(uname -m)" ;;
esac
for t in curl sha256sum; do command -v $t >/dev/null || die "needs $t"; done

# ---- the program ----
from=${base:-$RELEASE_BASE}
signed=1
if [ -z "$from" ]; then from=$PLATFORM_BASE; signed=0; fi
[ -n "$from" ] || die "no --base-url (where the release is)"
case "$from" in
    https://*) ;;
    http://*) [ $insecure = 1 ] || [ $signed = 1 ] || die "$from is not https (a test: --insecure-http)" ;;
    *) die "--base-url must be an https URL" ;;
esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
file="ycode-platform-linux-$arch"
dir="$from"; [ $signed = 0 ] && dir="$from/install"
curl -fsSL --proto '=https,http' -o "$tmp/SHA256SUMS" "$dir/SHA256SUMS" || die "could not fetch $dir/SHA256SUMS"
if [ $signed = 1 ]; then
    [ -n "$RELEASE_KEY" ] || [ -n "${YCP_RELEASE_KEY:-}" ] || die "this script has no release key to check the download with"
    command -v openssl >/dev/null || die "needs openssl (to check the release's signature)"
    curl -fsSL -o "$tmp/SHA256SUMS.sig" "$dir/SHA256SUMS.sig" || die "the release has no signature"
    printf '%s\n' "${YCP_RELEASE_KEY:-$RELEASE_KEY}" | sed 's/\\n/\n/g' > "$tmp/release.pub"
    openssl pkeyutl -verify -pubin -inkey "$tmp/release.pub" -rawin -in "$tmp/SHA256SUMS" -sigfile "$tmp/SHA256SUMS.sig" >/dev/null 2>&1 \
        || die "the release's signature does not check out: not installed"
fi
curl -fsSL -o "$tmp/$file" "$dir/$file" || die "could not fetch $dir/$file"
want=$(awk -v f="$file" '$2 == f || $2 == "*"f {print $1}' "$tmp/SHA256SUMS")
got=$(sha256sum "$tmp/$file" | cut -d' ' -f1)
[ -n "$want" ] && [ "$want" = "$got" ] || die "$file does not match SHA256SUMS: not installed"
chmod 755 "$tmp/$file"
install -m 755 "$tmp/$file" "$BIN.new" && mv -f "$BIN.new" "$BIN"
say "installed $BIN ($("$BIN" version 2>/dev/null || echo "$arch"))"

# ---- the user, the folders ----
id "$USER_" >/dev/null 2>&1 || useradd --system --home-dir "$DATA" --shell /usr/sbin/nologin "$USER_"
mkdir -p "$DATA" "$ETC"
chown "$USER_:$USER_" "$DATA" && chmod 700 "$DATA"
chmod 755 "$ETC"

unit_file() {   # unit_file <description> <ExecStart>
    cat > "/etc/systemd/system/$unit.service" <<EOF
[Unit]
Description=$1
After=network-online.target
Wants=network-online.target

[Service]
User=$USER_
EnvironmentFile=$ETC/$unit.env
ExecStart=$2
Restart=always
RestartSec=3
AmbientCapabilities=CAP_NET_BIND_SERVICE
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=$DATA
PrivateTmp=yes
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
EOF
}

if [ $mode = relay ]; then
    [ -n "$token" ] || die "relay needs --token (the console's add relay server gives it)"
    [ -n "$control" ] || { [ -n "$PLATFORM_BASE" ] && control=$(printf '%s' "$PLATFORM_BASE" | sed 's|^https://|wss://|; s|^http://|ws://|')/node; }
    [ -n "$control" ] || die "relay needs --control wss://PLATFORM/node"
    if [ -z "$public" ]; then   # this machine's address as the platform sees it
        api=$(printf '%s' "$control" | sed 's|^wss://|https://|; s|^ws://|http://|; s|/node$||')
        public=$(curl -fsS "$api/api/whoami" 2>/dev/null | sed -n 's/.*"ip": *"\([^"]*\)".*/\1/p')
        [ -n "$public" ] || die "could not tell this machine's public address: give --public"
    fi
    umask 077
    cat > "$ETC/$unit.env" <<EOF
YCP_JOIN=$token
YCP_CONTROL=$control
YCP_PUBLIC=$public
YCP_REGION=$region
EOF
    chown root:"$USER_" "$ETC/$unit.env" && chmod 640 "$ETC/$unit.env"
    unit_file "ycode-platform relay server" "$BIN relay --listen :$port --port $port --udp :$udp --udp-port $udp --dev-tls"
    systemctl daemon-reload
    systemctl enable "$unit" >/dev/null 2>&1
    systemctl restart "$unit"
    for i in $(seq 1 30); do journalctl -u "$unit" -n 20 --no-pager 2>/dev/null | grep -q "joined the platform" && break; sleep 1; done
    if journalctl -u "$unit" -n 20 --no-pager 2>/dev/null | grep -q "joined the platform"; then
        say "relay server running: joined $control as $public (open TCP $port and UDP $udp)"
    else
        say "relay server started but has not joined yet: journalctl -u $unit"
    fi
    exit 0
fi

# ---- the platform ----
host=${domain:-$public}
[ -n "$host" ] || die "give --domain NAME (a certificate of its own) or --public HOST"
tls="--no-tls"
if [ $notls = 0 ]; then
    if [ -n "$domain" ]; then tls="--domain $domain"
    elif [ -n "$cert" ]; then
        install -o "$USER_" -m 600 "$cert" "$DATA/tls.crt" && install -o "$USER_" -m 600 "$key" "$DATA/tls.key"
        tls="--cert $DATA/tls.crt --key $DATA/tls.key"
    else tls="--dev-tls"; say "no --domain or --cert: a self-signed certificate (YCode works with it; browsers warn)"
    fi
fi
first=0
if [ ! -f "$DATA/keys.json" ]; then
    first=1
    initargs="--data $DATA --public $host --port $port --udp-port $udp"
    [ $notls = 1 ] && initargs="$initargs --no-tls"
    runuser -u "$USER_" -- "$BIN" init $initargs --name "$name" >/dev/null
fi
umask 077
printf 'YCP_ARGS=%s\n' "$tls --listen :$port --udp :$udp${extra:+ $extra}" > "$ETC/$unit.env"
chown root:"$USER_" "$ETC/$unit.env" && chmod 640 "$ETC/$unit.env"
unit_file "ycode-platform" "$BIN serve --data $DATA \$YCP_ARGS"
systemctl daemon-reload
systemctl enable "$unit" >/dev/null 2>&1
pw=''
if [ $first = 1 ] && [ -n "$admin" ]; then
    pw=$(head -c 12 /dev/urandom | base64 | tr -d '/+=' | cut -c1-16)
    runuser -u "$USER_" -- "$BIN" account add --data "$DATA" --login "$admin" --password "$pw" --admin >/dev/null
fi
systemctl restart "$unit"
scheme=https; [ $notls = 1 ] && scheme=http
# up yet? (with --domain the name too: a certificate of its own answers only to it, not to 127.0.0.1)
for i in $(seq 1 30); do
    [ -n "$domain" ] && curl -fsk -o /dev/null --resolve "$domain:$port:127.0.0.1" "https://$domain:$port/healthz" 2>/dev/null && break
    curl -fsk -o /dev/null "https://127.0.0.1:$port/healthz" 2>/dev/null && break; curl -fs -o /dev/null "http://127.0.0.1:$port/healthz" 2>/dev/null && break; sleep 1
done
say ""
say "ycode-platform is running (systemctl status $unit)"
say "  web:      https://$host$([ "$port" = 443 ] || printf ':%s' "$port")/"
[ -n "$pw" ] && say "  admin:    $admin  password: $pw  (shown this once: change it on the account page)"
say "  for YCode: $("$BIN" config --data "$DATA" --link 2>/dev/null | cut -c1-60)...   (ycode-platform config --data $DATA --link)"
say "  open TCP $port and UDP $udp; keep a copy of $DATA/keys.json somewhere offline"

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
#   again later: the same line upgrades (the data is kept); --update replaces the program of what is installed here
#   (the platform, a relay server or both; their settings kept) and restarts it; --uninstall removes the service and
#   the program (not the data in /var/lib/ycode-platform).
#
#   guided (a wizard: the language, what to do, each setting asked and checked, a summary to confirm):
#     curl -fsSL https://RELEASES/install.sh | sudo sh            with no options, on a terminal
#     ... | sudo sh -s -- --interactive [--lang zh|en]           the same, asked for
#   (the answers are read from /dev/tty, so `curl | sh` works; with options and no --interactive nothing is asked)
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
update=0; interactive=0; lang=''; devtls=0; lport=''
[ $# = 0 ] && interactive=2   # (no options: the wizard when there is a terminal to ask on)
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
        --listen-port) lport=$2; shift ;;   # (the port it listens on when not the public one: behind a proxy)
        --udp-port) udp=$2; shift ;;
        --token) token=$2; shift ;;
        --control) control=$2; shift ;;
        --region) region=$2; shift ;;
        --serve-args) extra=$2; shift ;;   # (more for serve, e.g. "--signup open")
        --base-url) base=$2; shift ;;
        --insecure-http) insecure=1 ;;     # (a test's local server: http is allowed only with this)
        --uninstall) uninstall=1 ;;
        --update) update=1 ;;
        -i|--interactive) interactive=1 ;;
        --lang) lang=$2; shift ;;
        -h|--help) sed -n '2,27p' "$0" 2>/dev/null || true; exit 0 ;;
        *) die "unknown option: $1" ;;
    esac
    shift
done

[ "$(id -u)" = 0 ] || die "run it as root (sudo sh -s -- ...)"
[ "$(uname -s)" = Linux ] || die "Linux only (on other systems use the container)"
command -v systemctl >/dev/null || die "no systemd here (use the container)"

# ---- the wizard (interactive) ----
case "${lang:-${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}}" in zh*|ZH*) lang=zh ;; *) lang=en ;; esac
T() { if [ "$lang" = zh ]; then printf '%s' "$2"; else printf '%s' "$1"; fi; }   # T english chinese
tty_ok() { [ -r /dev/tty ] && [ -w /dev/tty ] && (: </dev/tty) 2>/dev/null; }
if [ $interactive = 2 ]; then if tty_ok; then interactive=1; else interactive=0; fi; fi
[ $interactive = 1 ] && ! tty_ok && die "no terminal to ask on (give the options instead: --help)"
out() { printf '%s\n' "$*" >/dev/tty; }
bold() { printf '\033[1m%s\033[0m\n' "$*" >/dev/tty; }
dim() { printf '\033[2m%s\033[0m\n' "$*" >/dev/tty; }
warn() { printf '\033[33m! %s\033[0m\n' "$*" >/dev/tty; }
STEP=0; STEPS=0
step() { STEP=$((STEP + 1)); out ""; bold "[$STEP/$STEPS] $*"; }
# ask VAR "question" [default]: the answer read from the terminal (the default when empty)
ask() {
    __v=$1; __q=$2; __d=${3:-}
    if [ -n "$__d" ]; then printf '%s [%s]: ' "$__q" "$__d" >/dev/tty; else printf '%s: ' "$__q" >/dev/tty; fi
    IFS= read -r __a </dev/tty || __a=''
    [ -n "$__a" ] || __a=$__d
    eval "$__v=\$__a"
}
ask_secret() {   # ask_secret VAR "question": not echoed
    printf '%s: ' "$2" >/dev/tty
    stty -echo </dev/tty 2>/dev/null; IFS= read -r __a </dev/tty || __a=''; stty echo </dev/tty 2>/dev/null; printf '\n' >/dev/tty
    eval "$1=\$__a"
}
# choose VAR "question" default "option 1" "option 2" ...: the number chosen (1-based)
choose() {
    __v=$1; __q=$2; __d=$3; shift 3
    out "$__q"
    __n=0; for __o in "$@"; do __n=$((__n + 1)); out "  $__n) $__o"; done
    while :; do
        printf '%s [%s]: ' "$(T "Choose" "请选择")" "$__d" >/dev/tty
        IFS= read -r __a </dev/tty || __a=''
        [ -n "$__a" ] || __a=$__d
        case "$__a" in *[!0-9]*|'') ;; *) [ "$__a" -ge 1 ] && [ "$__a" -le $__n ] && break ;; esac
        warn "$(T "a number from 1 to $__n" "请输入 1 到 $__n 之间的数字")"
    done
    eval "$__v=\$__a"
}
yesno() {   # yesno "question" y|n: true for yes
    __d=$2
    while :; do
        printf '%s [%s]: ' "$1" "$([ "$__d" = y ] && echo Y/n || echo y/N)" >/dev/tty
        IFS= read -r __a </dev/tty || __a=''
        [ -n "$__a" ] || __a=$__d
        case "$__a" in y|Y|yes|YES|是) return 0 ;; n|N|no|NO|否) return 1 ;; esac
    done
}
valid_host() { case "$1" in ''|*[!A-Za-z0-9.:-]*|.*|*.) return 1 ;; esac; return 0; }
valid_port() { case "$1" in ''|*[!0-9]*) return 1 ;; esac; [ "$1" -ge 1 ] && [ "$1" -le 65535 ]; }
bare_host() { printf '%s' "$1" | sed -e 's|^[a-z]*://||' -e 's|/.*$||'; }   # "https://h:1/x" -> "h:1"
ask_until() {   # ask_until VAR "question" default check "why not": asked again until check passes
    while :; do ask "$1" "$2" "$3"; eval "__x=\$$1"; $4 "$__x" && return 0; warn "$5"; done
}
installed() { [ -e "/etc/systemd/system/$1.service" ]; }
state_of() {   # what this machine has of a unit, for a person
    if ! installed "$1"; then T "not installed" "未安装"; return; fi
    v=$("$BIN" version 2>/dev/null || echo "?")
    if systemctl is-active --quiet "$1"; then printf '%s %s' "$v" "$(T "(running)" "（运行中）")"
    else printf '%s %s' "$v" "$(T "(stopped)" "（已停止）")"; fi
}
port_user() {   # who listens on a TCP port now ("" none, or a process name)
    command -v ss >/dev/null || return 0
    ss -Hltnp "sport = :$1" 2>/dev/null | sed -n 's/.*users:(("\([^"]*\)".*/\1/p' | head -1
}

wizard_platform() {
    STEPS=5
    step "$(T "How browsers and YCode reach it" "访问方式")"
    choose how "$(T "Its certificate:" "证书：")" 1 \
        "$(T "My domain, a certificate from Let's Encrypt (automatic; the name must point here, TCP 443 open)" "我的域名，自动申请 Let's Encrypt 证书（域名要解析到这台机器，开放 TCP 443）")" \
        "$(T "Behind my reverse proxy (it gives HTTPS; the platform speaks plain HTTP)" "放在我的反向代理后面（代理提供 HTTPS，平台用明文 HTTP）")" \
        "$(T "My own certificate files (PEM)" "使用我自己的证书文件（PEM）")" \
        "$(T "A test: a self-signed certificate (an IP address is fine; browsers warn)" "测试：自签名证书（可以只用 IP；浏览器会警告）")"
    step "$(T "Its address and ports" "地址和端口")"
    case $how in
        1) ask_until domain "$(T "The domain" "域名")" "" valid_host "$(T "a host name such as plat.example.com" "请输入域名，例如 plat.example.com")"
           domain=$(bare_host "$domain"); domain=${domain%%:*}; public='' ;;
        2) ask_until public "$(T "The public host name (as the proxy serves it)" "对外的域名（代理上配置的）")" "" valid_host "$(T "a host name such as plat.example.com" "请输入域名，例如 plat.example.com")"
           public=$(bare_host "$public"); notls=1 ;;
        3) ask_until public "$(T "The host name on the certificate" "证书上的域名")" "" valid_host "$(T "a host name such as plat.example.com" "请输入域名，例如 plat.example.com")"
           public=$(bare_host "$public")
           while :; do ask cert "$(T "The certificate file (PEM, the full chain)" "证书文件（PEM，完整链）")" ""; [ -r "$cert" ] && break; warn "$(T "no such file: $cert" "找不到文件：$cert")"; done
           while :; do ask key "$(T "Its key file (PEM)" "私钥文件（PEM）")" ""; [ -r "$key" ] && break; warn "$(T "no such file: $key" "找不到文件：$key")"; done ;;
        4) guess=$(curl -fsS --max-time 5 https://api.ipify.org 2>/dev/null || true)
           ask_until public "$(T "This machine's public IP or host name" "这台机器的公网 IP 或域名")" "$guess" valid_host "$(T "an IP address or a host name" "请输入 IP 或域名")"
           public=$(bare_host "$public"); devtls=1 ;;
    esac
    if [ $how = 2 ]; then
        ask_until port "$(T "The proxy's public HTTPS port" "代理对外的 HTTPS 端口")" 443 valid_port "$(T "a port from 1 to 65535" "端口是 1 到 65535 的数字")"
        ask_until lport "$(T "The local port the proxy forwards to (HTTP and WebSocket)" "代理转发到的本机端口（HTTP 和 WebSocket）")" 8080 valid_port "$(T "a port from 1 to 65535" "端口是 1 到 65535 的数字")"
        dim "$(T "The proxy must pass WebSocket upgrades (/sig, /relay, /node) to 127.0.0.1:$lport." "代理需要把 WebSocket 升级（/sig、/relay、/node）转发到 127.0.0.1:$lport。")"
    else
        ask_until port "$(T "TCP port (the web pages, signaling, the WS relay)" "TCP 端口（网页、信令、WS 中转）")" 443 valid_port "$(T "a port from 1 to 65535" "端口是 1 到 65535 的数字")"
    fi
    [ $how = 1 ] && [ "$port" != 443 ] && warn "$(T "Let's Encrypt checks on port 443: the certificate needs 443 public (a port forward to $port is fine)" "Let's Encrypt 在 443 端口验证：公网的 443 要能到这里（转发到 $port 也可以）")"
    ask_until udp "$(T "UDP port (the UDP relay)" "UDP 端口（UDP 中转）")" 3478 valid_port "$(T "a port from 1 to 65535" "端口是 1 到 65535 的数字")"
    u=$(port_user "${lport:-$port}"); [ -n "$u" ] && [ "$u" != ycode-platform ] && warn "$(T "TCP ${lport:-$port} is in use by $u now: stop it, or choose another port" "TCP ${lport:-$port} 正被 $u 占用：先停掉它，或换一个端口")"
    step "$(T "The platform" "平台信息")"
    ask name "$(T "Its name (shown in YCode)" "平台名称（YCode 里显示）")" "${name:-ycode platform}"
    if [ -f "$DATA/keys.json" ]; then
        dim "$(T "This machine has a platform already ($DATA): its keys and accounts are kept; no new administrator." "这台机器已经有平台数据（$DATA）：密钥和账号都保留，不再创建管理员。")"
    else
        while :; do ask admin "$(T "The first administrator's email (its password is shown once at the end)" "第一个管理员的邮箱（密码在最后显示一次）")" ""; case "$admin" in *@*.*) break ;; esac; warn "$(T "an email address" "请输入邮箱地址")"; done
    fi
    step "$(T "Who may sign up" "注册方式")"
    choose su "$(T "Sign-up on the web pages (the console can change it later):" "网页注册（之后可在控制台修改）：")" 1 \
        "$(T "By invitation only" "仅限邀请")" "$(T "Open to anyone" "开放注册")" "$(T "Off (the administrator adds accounts)" "关闭（由管理员添加账号）")"
    case $su in
        1) extra="--signup invite"; sul=$(T "by invitation" "仅限邀请") ;;
        2) extra="--signup open"; sul=$(T "open" "开放注册") ;;
        3) extra="--signup off"; sul=$(T "off" "关闭") ;;
    esac
    step "$(T "Check and install" "确认并安装")"
    out "  $(T "address:" "地址：") ${domain:-$public}:$port  (UDP $udp)${lport:+  $(T "listens on" "本机监听") 127.0.0.1:$lport}"
    case $how in 1) c="Let's Encrypt" ;; 2) c="$(T "your proxy" "你的反向代理")" ;; 3) c="$cert" ;; 4) c="$(T "self-signed" "自签名")" ;; esac
    out "  $(T "certificate:" "证书：") $c"
    out "  $(T "name:" "名称：") $name"
    [ -n "$admin" ] && out "  $(T "administrator:" "管理员：") $admin"
    out "  $(T "sign-up:" "注册：") $sul"
    out "  $(T "installs:" "安装到：") $BIN, $DATA, systemd: ycode-platform"
    yesno "$(T "Install now?" "现在安装？")" y || { out "$(T "Nothing changed." "没有做任何修改。")"; exit 0; }
    mode=platform
}

wizard_relay() {
    STEPS=3
    step "$(T "The platform it joins" "要加入的平台")"
    dim "$(T "In the platform's console: Relay servers -> Add: it shows the join token (pasting its whole install line works too)." "在平台控制台：中转服务器 -> 添加，会给出加入令牌（直接粘贴它给的整行安装命令也可以）。")"
    while :; do
        ask line "$(T "The platform's address, or the console's line" "平台地址，或控制台给的整行命令")" "${PLATFORM_BASE#https://}"
        case "$line" in *--token*) token=$(printf '%s' "$line" | sed -n 's/.*--token[ =]\([^ ]*\).*/\1/p'); region=$(printf '%s' "$line" | sed -n 's/.*--region[ =]\([^ ]*\).*/\1/p')
                       line=$(printf '%s' "$line" | sed -n 's|.*curl[^h]*\(https\{0,1\}://[^/ ]*\).*|\1|p') ;; esac
        h=$(bare_host "$line"); valid_host "$h" && break
        warn "$(T "an address such as plat.example.com" "请输入平台地址，例如 plat.example.com")"
    done
    control="wss://$h/node"
    case "$line" in http://*) control="ws://$h/node" ;; esac
    api=$(printf '%s' "$control" | sed 's|^wss://|https://|; s|^ws://|http://|; s|/node$||')
    if curl -fksS --max-time 10 -o /dev/null "$api/healthz" 2>/dev/null; then dim "$(T "reached $api" "已连通 $api")"
    else warn "$(T "$api does not answer now (it is tried again when the relay starts)" "$api 现在连不上（中转启动时会再试）")"; fi
    while [ -z "$token" ] || ! printf '%s' "$token" | grep -q '^[A-Za-z0-9_-]*\.[A-Za-z0-9_-]*$'; do
        [ -n "$token" ] && warn "$(T "a token looks like ID.SECRET" "令牌的格式是 ID.SECRET")"
        ask_secret token "$(T "The join token (not shown as typed)" "加入令牌（输入时不显示）")"
    done
    step "$(T "This relay server" "这台中转服务器")"
    guess=$(curl -fksS --max-time 10 "$api/api/whoami" 2>/dev/null | sed -n 's/.*"ip": *"\([^"]*\)".*/\1/p')
    ask_until public "$(T "Its public IP or host name (as devices reach it)" "它的公网 IP 或域名（设备连它用的）")" "$guess" valid_host "$(T "an IP address or a host name" "请输入 IP 或域名")"
    ask region "$(T "Its region (a label in the console, optional)" "所在地区（控制台里显示的标签，可留空）")" "$region"
    ask_until port "$(T "TCP port (the WS relay)" "TCP 端口（WS 中转）")" 443 valid_port "$(T "a port from 1 to 65535" "端口是 1 到 65535 的数字")"
    ask_until udp "$(T "UDP port (the UDP relay)" "UDP 端口（UDP 中转）")" 3478 valid_port "$(T "a port from 1 to 65535" "端口是 1 到 65535 的数字")"
    u=$(port_user "$port"); [ -n "$u" ] && [ "$u" != ycode-platform ] && warn "$(T "TCP $port is in use by $u now" "TCP $port 正被 $u 占用")"
    step "$(T "Check and install" "确认并安装")"
    out "  $(T "platform:" "平台：") $api"
    out "  $(T "this server:" "本机：") $public  (TCP $port, UDP $udp)${region:+  $region}"
    out "  $(T "installs:" "安装到：") $BIN, systemd: ycode-relay"
    yesno "$(T "Install now?" "现在安装？")" y || { out "$(T "Nothing changed." "没有做任何修改。")"; exit 0; }
    mode=relay
}

if [ $interactive = 1 ]; then
    out ""
    bold "YCode platform $(T "installer" "安装向导")"
    choose l "Language / 语言" "$([ "$lang" = zh ] && echo 2 || echo 1)" "English" "中文"
    [ "$l" = 2 ] && lang=zh || lang=en
    out ""
    out "$(T "On this machine:" "这台机器上：")"
    out "  $(T "platform" "平台") $(state_of ycode-platform)"
    out "  $(T "relay server" "中转服务器") $(state_of ycode-relay)"
    out ""
    if installed ycode-platform || installed ycode-relay; then
        choose what "$(T "What to do:" "要做什么：")" 1 "$(T "Update (the program replaced, the settings and data kept)" "更新（替换程序，保留设置和数据）")" \
            "$(T "Install the platform (again: its settings asked anew, data kept)" "安装平台（重新安装：重新填写设置，保留数据）")" \
            "$(T "Install a relay server" "安装中转服务器")" "$(T "Uninstall" "卸载")" "$(T "Quit" "退出")"
    else
        choose what "$(T "What to do:" "要做什么：")" 1 "$(T "Install the platform" "安装平台")" "$(T "Install a relay server (joins a platform)" "安装中转服务器（加入一个平台）")" "$(T "Quit" "退出")"
        what=$((what + 1)); [ $what = 4 ] && what=5
    fi
    case $what in
        1) update=1 ;;
        2) wizard_platform ;;
        3) wizard_relay ;;
        4) choose un "$(T "Uninstall which:" "卸载哪个：")" 1 "$(T "the platform" "平台")" "$(T "the relay server" "中转服务器")"
           [ "$un" = 2 ] && mode=relay
           yesno "$(T "Remove the service and the program? (the data in $DATA stays)" "删除服务和程序？（$DATA 里的数据保留）")" n || exit 0
           uninstall=1 ;;
        5) exit 0 ;;
    esac
    out ""
fi
unit=ycode-platform; [ $mode = relay ] && unit=ycode-relay
if [ $uninstall = 0 ] && [ $update = 0 ]; then   # (what is missing said before anything is downloaded)
    if [ $mode = platform ]; then [ -n "${domain:-$public}" ] || die "give --domain NAME (a certificate of its own) or --public HOST (or run it with no options on a terminal: it asks)"
    else [ -n "$token" ] || die "relay needs --token (the console's add relay server gives it)"; fi
fi

if [ $uninstall = 1 ]; then
    systemctl disable --now "$unit" 2>/dev/null || true
    rm -f "/etc/systemd/system/$unit.service" "$ETC/$unit.env"
    systemctl daemon-reload
    [ -e /etc/systemd/system/ycode-platform.service ] || [ -e /etc/systemd/system/ycode-relay.service ] || rm -f "$BIN"
    say "$(T "removed $unit (the data in $DATA is kept)" "已删除 $unit（$DATA 里的数据保留）")"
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

if [ $update = 1 ]; then   # what is installed restarted on the new program, its settings as they were
    n=0
    for u in ycode-platform ycode-relay; do
        installed "$u" || continue
        systemctl restart "$u" && n=$((n + 1))
        sleep 2
        if systemctl is-active --quiet "$u"; then say "$u: $(T "restarted on" "已重启，版本") $("$BIN" version 2>/dev/null)"
        else say "$u: $(T "did not start: journalctl -u $u" "没有起来：journalctl -u $u")"; fi
    done
    [ $n -gt 0 ] || say "$(T "nothing installed here to update (the program is in place: install the platform or a relay server)" "这里没有已安装的服务可更新（程序已放好：可以安装平台或中转服务器）")"
    exit 0
fi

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
        say "$(T "relay server running: joined $control as $public (open TCP $port and UDP $udp)" "中转服务器已运行：已作为 $public 加入 $control（开放 TCP $port 和 UDP $udp）")"
    else
        say "$(T "relay server started but has not joined yet: journalctl -u $unit" "中转服务器已启动，但还没加入平台：journalctl -u $unit")"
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
    else tls="--dev-tls"; [ $devtls = 1 ] || say "no --domain or --cert: a self-signed certificate (YCode works with it; browsers warn)"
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
lp=${lport:-$port}
printf 'YCP_ARGS=%s\n' "$tls --listen :$lp --udp :$udp${extra:+ $extra}" > "$ETC/$unit.env"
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
# up yet? (with --domain the name too: a certificate of its own answers only to it, not to 127.0.0.1)
for i in $(seq 1 30); do
    [ -n "$domain" ] && curl -fsk -o /dev/null --resolve "$domain:$port:127.0.0.1" "https://$domain:$port/healthz" 2>/dev/null && break
    curl -fsk -o /dev/null "https://127.0.0.1:$lp/healthz" 2>/dev/null && break; curl -fs -o /dev/null "http://127.0.0.1:$lp/healthz" 2>/dev/null && break; sleep 1
done
addr=$host$([ "$port" = 443 ] || printf ':%s' "$port")
say ""
say "$(T "ycode-platform is running" "ycode-platform 已在运行") (systemctl status $unit)"
say "  $(T "web:" "网页：") https://$addr/"
[ -n "$pw" ] && say "  $(T "admin:" "管理员：") $admin  $(T "password:" "密码：") $pw  $(T "(shown this once: change it on the account page)" "（只显示这一次：请在账号页修改）")"
if [ "$tls" = "--dev-tls" ]; then   # (a self-signed certificate: YCode cannot fetch the config by the address; the link carries it)
    say "  $(T "in YCode (the computer to reach):" "在 YCode 里（要被连接的电脑）：") $(T "Settings > Devices & remote > This computer as a host > the platform: paste this link" "设置 > 设备与远程 > 本机作为主机 > 平台：粘贴这个链接")"
    say "    $("$BIN" config --data "$DATA" --link 2>/dev/null)"
else
    say "  $(T "in YCode (the computer to reach):" "在 YCode 里（要被连接的电脑）：") $(T "Settings > Devices & remote > This computer as a host > the platform:" "设置 > 设备与远程 > 本机作为主机 > 平台：填") $addr"
    say "  $(T "its link:" "平台链接：") ycode-platform config --data $DATA --link"
fi
say "  $(T "open TCP $port and UDP $udp; keep a copy of $DATA/keys.json somewhere offline" "开放 TCP $port 和 UDP $udp；把 $DATA/keys.json 另存一份到离线的地方")"

#!/bin/sh
# Installs ycode-platform on Linux: the platform, or a relay server that joins one; as a systemd service or as a
# Docker container (docs/deploy.md).
#
#   guided: with no options on a terminal it is a wizard (English or 中文): what is installed here, then install the
#   platform or a relay server (as a service or a container), update, uninstall; each setting asked and checked, a
#   summary to confirm. The answers are read from /dev/tty, so `curl | sh` works.
#     curl -fsSL https://github.com/yaibest/ycode-platform/releases/latest/download/install.sh | sudo sh
#     ... | sudo sh -s -- --interactive [--lang zh|en]          asked even with options given
#
#   without questions (options given):
#   the platform, a certificate of its own (Let's Encrypt, renewed by itself):
#     ... | sudo sh -s -- --domain plat.example.com --admin you@example.com
#   behind a reverse proxy on this machine (any: nginx, Caddy, Traefik, a WAF ...): plain HTTP on 127.0.0.1:8080,
#   the proxy's X-Forwarded-For believed:
#     ... | sudo sh -s -- --public plat.example.com --behind-proxy [--listen-port 8080] [--trust-proxy 127.0.0.1]
#     ... add --nginx --cert C.pem --key K.pem      to write this machine's nginx site too (the certificate is nginx's)
#   a certificate of yours:  ... --public plat.example.com --cert C.pem --key K.pem
#   a relay server (the console's "add relay server" gives this line, from the platform itself):
#     curl -fsSL https://PLATFORM/install.sh | sudo sh -s -- relay --token ID.SECRET
#   --docker: as a container (ghcr.io/yaibest/ycode-platform, ycode-relay) instead of a service
#   --update: what is installed here (the platform, a relay server, either way) on this release, its settings kept
#   --uninstall: the service or the container and the program removed (not the data); --help: this text
#
# Where the program comes from: --base-url (a release: SHA256SUMS signed, checked with the public key below by
# openssl), or the platform this script came from (PLATFORM_BASE: its own build; its HTTPS is the trust). Every
# download is checked against SHA256SUMS. Needs root, curl, sha256sum (and openssl for a release); systemd for a
# service, Docker for a container (the wizard offers to install it).
set -eu

PLATFORM_BASE=''              # (set by the platform serving this script)
RELAY_IMAGE=''                # (set by the platform serving this script: the relay image of its version)
RELEASE_BASE=''               # (set by deploy/build-release.sh: where its files are)
RELEASE_KEY=''                # (set by deploy/build-release.sh: the Ed25519 public key that signs SHA256SUMS, PEM)

BIN=/usr/local/bin/ycode-platform
DATA=/var/lib/ycode-platform
ETC=/etc/ycode-platform
USER_=ycode-platform
IMAGE_REPO=ghcr.io/yaibest

say() { printf '%s\n' "$*"; }
die() { printf 'install: %s\n' "$*" >&2; exit 1; }

mode=platform; domain=''; public=''; cert=''; key=''; proxy=0; admin=''; name='ycode platform'
port=443; udp=3478; pudp=''; token=''; control=''; base=''; insecure=0; uninstall=0; region=''; extra=''
update=0; interactive=0; lang=''; devtls=0; lport=''; bind=''; trust=''; method=linux; tag=''; nginx=0
[ $# = 0 ] && interactive=2   # (no options: the wizard when there is a terminal to ask on)
while [ $# -gt 0 ]; do
    case "$1" in
        relay) mode=relay ;;
        --domain) domain=$2; shift ;;
        --public) public=$2; shift ;;
        --cert) cert=$2; shift ;;
        --key) key=$2; shift ;;
        --behind-proxy|--no-tls) proxy=1 ;;   # (--no-tls: the older name of the same, "a TLS proxy in front")
        --listen-port) lport=$2; shift ;;    # (behind a proxy: the local port it forwards to, default 8080)
        --bind) bind=$2; shift ;;            # (behind a proxy: the address listened on, default 127.0.0.1)
        --trust-proxy) trust=$2; shift ;;    # (the proxies whose X-Forwarded-For names the client)
        --nginx) nginx=1 ;;
        --admin) admin=$2; shift ;;
        --name) name=$2; shift ;;
        --port) port=$2; shift ;;
        --udp-port) udp=$2; shift ;;
        --probe-port) pudp=$2; shift ;;     # (the NAT probe's second UDP port, default 3479)
        --token) token=$2; shift ;;
        --control) control=$2; shift ;;
        --region) region=$2; shift ;;
        --serve-args) extra=$2; shift ;;   # (more for serve, e.g. "--signup open")
        --base-url) base=$2; shift ;;
        --insecure-http) insecure=1 ;;     # (a test's local server: http is allowed only with this)
        --docker) method=docker ;;
        --image-tag) tag=$2; shift ;;
        --image-repo) IMAGE_REPO=$2; shift ;;
        --uninstall) uninstall=1 ;;
        --update) update=1 ;;
        -i|--interactive) interactive=1 ;;
        --lang) lang=$2; shift ;;
        -h|--help) sed -n '2,29p' "$0" 2>/dev/null || true; exit 0 ;;
        *) die "unknown option: $1" ;;
    esac
    shift
done

[ "$(id -u)" = 0 ] || die "run it as root (sudo sh -s -- ...)"
probe_port() {   # (after the UDP port is known; `if`s: a last `[ ] &&` that is false would end the script here, set -e)
    if [ -z "$pudp" ]; then pudp=3479; if [ "$udp" = 3479 ]; then pudp=3480; fi; fi
}
[ "$(uname -s)" = Linux ] || die "Linux only"

# ---- the terminal: the language, asking ----
case "${lang:-${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}}" in zh*|ZH*) lang=zh ;; *) lang=en ;; esac
T() { if [ "$lang" = zh ]; then printf '%s' "$2"; else printf '%s' "$1"; fi; }   # T english chinese
tty_ok() { [ -r /dev/tty ] && [ -w /dev/tty ] && (: </dev/tty) 2>/dev/null; }
if [ $interactive = 2 ]; then if tty_ok; then interactive=1; else interactive=0; fi; fi
[ $interactive = 1 ] && ! tty_ok && die "no terminal to ask on (give the options instead: --help)"
TTY=/dev/stdout; [ $interactive = 1 ] && TTY=/dev/tty   # (the wizard's words on the terminal; without one, the output)
out() { printf '%s\n' "$*" >"$TTY"; }
bold() { printf '\033[1m%s\033[0m\n' "$*" >"$TTY"; }
dim() { printf '\033[2m%s\033[0m\n' "$*" >"$TTY"; }
warn() { if [ $interactive = 1 ]; then printf '\033[33m! %s\033[0m\n' "$*" >"$TTY"; else printf '! %s\n' "$*"; fi; }
good() { if [ $interactive = 1 ]; then printf '\033[32m✓ %s\033[0m\n' "$*" >"$TTY"; else printf 'ok %s\n' "$*"; fi; }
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
valid_ip() { case "$1" in ''|*[!0-9A-Fa-f.:]*) return 1 ;; esac; return 0; }
bare_host() { printf '%s' "$1" | sed -e 's|^[a-z]*://||' -e 's|/.*$||'; }   # "https://h:1/x" -> "h:1"
ask_until() {   # ask_until VAR "question" default check "why not": asked again until check passes
    while :; do ask "$1" "$2" "$3"; eval "__x=\$$1"; $4 "$__x" && return 0; warn "$5"; done
}
ask_port() { ask_until "$1" "$2" "$3" valid_port "$(T "a port from 1 to 65535" "端口是 1 到 65535 的数字")"; }
ask_file() { while :; do ask "$1" "$2" ""; eval "__x=\$$1"; [ -r "$__x" ] && return 0; warn "$(T "no such file: $__x" "找不到文件：$__x")"; done; }
q() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"; }   # a shell word, single-quoted

# ---- what is here ----
has_systemd() { command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; }
has_docker() { command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; }
linux_installed() { [ -e "/etc/systemd/system/$1.service" ]; }
docker_installed() { [ -x "$ETC/$1-docker.sh" ]; }
installed() { linux_installed "$1" || docker_installed "$1"; }
state_of() {   # what this machine has of a unit, for a person
    if linux_installed "$1"; then
        v=$("$BIN" version 2>/dev/null || echo "?")
        if systemctl is-active --quiet "$1"; then printf '%s %s %s' "$(T "service" "服务")" "$v" "$(T "(running)" "（运行中）")"
        else printf '%s %s %s' "$(T "service" "服务")" "$v" "$(T "(stopped)" "（已停止）")"; fi
    elif docker_installed "$1"; then
        img=$(sed -n 's/^IMAGE=//p' "$ETC/$1-docker.sh")
        st=$(docker inspect -f '{{.State.Status}}' "$1" 2>/dev/null || echo "-")
        printf 'Docker %s (%s)' "$img" "$st"
    else T "not installed" "未安装"; fi
}
port_user() {   # who listens on a TCP port now ("" none, or a process name)
    command -v ss >/dev/null || return 0
    ss -Hltnp "sport = :$1" 2>/dev/null | sed -n 's/.*users:(("\([^"]*\)".*/\1/p' | head -1
}
docker0_ip() {   # Docker's default bridge on this machine (172.17.0.1 unless changed), "" none
    ip -4 -o addr show docker0 2>/dev/null | awk '{print $4}' | cut -d/ -f1 | head -1
}
docker_extra_nets() {   # Docker networks here outside 172.16.0.0/12 (its other pools: 192.168.x, 10.x), comma-separated
    has_docker || return 0
    docker network ls -q 2>/dev/null | xargs -r docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}} {{end}}' 2>/dev/null \
        | tr ' ' '\n' | grep -E '^(192\.168|10)\.' | sort -u | paste -sd, -
}
local_trust() {   # the proxies to believe for a proxy on this machine reaching the platform at $1
    case "$1" in
        127.0.0.1) printf '127.0.0.1,::1' ;;
        *) x=$(docker_extra_nets); printf '127.0.0.1,::1,172.16.0.0/12%s' "${x:+,$x}" ;;   # (a proxy in a container comes from its own network)
    esac
}
ufw_active() { command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; }
image_tag() {   # the images of this release ("latest" when this script is not a release's)
    if [ -n "$tag" ]; then printf '%s' "$tag"; return; fi
    t=$(printf '%s' "$RELEASE_BASE" | sed -n 's|.*/download/v\{0,1\}\([0-9][^/]*\)$|\1|p')
    printf '%s' "${t:-latest}"
}
image_of() {   # image_of platform|relay
    if [ "$1" = relay ] && [ -n "$RELAY_IMAGE" ] && [ -z "$tag" ]; then printf '%s' "$RELAY_IMAGE"; return; fi
    n=ycode-platform; [ "$1" = relay ] && n=ycode-relay
    printf '%s/%s:%s' "$IMAGE_REPO" "$n" "$(image_tag)"
}

# ---- the wizard ----
wizard_method() {   # a service or a container: the method variable
    step "$(T "How to install it" "安装方式")"
    sd=$(has_systemd && echo 1 || echo 0); dk=$(command -v docker >/dev/null 2>&1 && echo 1 || echo 0)
    l1="$(T "A Linux service (systemd; the program in /usr/local/bin)" "Linux 服务（systemd，程序装在 /usr/local/bin）")"
    l2="$(T "A Docker container (the image from GHCR)" "Docker 容器（GHCR 上的镜像）")"
    [ $sd = 0 ] && l1="$l1 $(T "— no systemd here" "—— 这里没有 systemd")"
    [ $dk = 0 ] && l2="$l2 $(T "— Docker not installed yet: offered" "—— 还没装 Docker：可以帮你装")"
    while :; do
        choose m "$(T "As:" "装成：")" "$([ $sd = 1 ] && echo 1 || echo 2)" "$l1" "$l2"
        [ "$m" = 1 ] && [ $sd = 0 ] && { warn "$(T "this machine has no systemd: choose Docker" "这台机器没有 systemd：请选 Docker")"; continue; }
        break
    done
    if [ "$m" = 2 ]; then
        method=docker
        if ! has_docker; then
            command -v docker >/dev/null 2>&1 && die "$(T "Docker is installed but not running: systemctl start docker" "Docker 已安装但没在运行：systemctl start docker")"
            yesno "$(T "Install Docker now (the official script, get.docker.com)?" "现在安装 Docker（官方脚本 get.docker.com）？")" y || { out "$(T "Nothing changed." "没有做任何修改。")"; exit 0; }
            need_docker=1
        fi
    fi
}

wizard_platform() {
    STEPS=6
    wizard_method
    step "$(T "How browsers and YCode reach it" "访问方式")"
    choose how "$(T "Its certificate:" "证书：")" 1 \
        "$(T "My domain, a certificate from Let's Encrypt (automatic; the name must point here, TCP 443 open)" "我的域名，自动申请 Let's Encrypt 证书（域名要解析到这台机器，开放 TCP 443）")" \
        "$(T "Behind a reverse proxy (any kind: nginx, Caddy, Traefik, a WAF, a load balancer ...; it has the certificate)" "放在反向代理后面（任何一种：nginx、Caddy、Traefik、WAF、负载均衡等；证书在它那里）")" \
        "$(T "My own certificate files (PEM)" "使用我自己的证书文件（PEM）")" \
        "$(T "A test: a self-signed certificate (an IP address is fine; browsers warn)" "测试：自签名证书（可以只用 IP；浏览器会警告）")"
    [ "$how" = 2 ] && proxy=1
    step "$(T "Its address and ports" "地址和端口")"
    case $how in
        1) ask_until domain "$(T "The domain" "域名")" "" valid_host "$(T "a host name such as plat.example.com" "请输入域名，例如 plat.example.com")"
           domain=$(bare_host "$domain"); domain=${domain%%:*}; public=''
           ask_port port "$(T "TCP port (the web pages, signaling, the WS relay)" "TCP 端口（网页、信令、WS 中转）")" 443
           [ "$port" != 443 ] && warn "$(T "Let's Encrypt checks on port 443: the public 443 must reach this machine" "Let's Encrypt 在 443 端口验证：公网的 443 必须能到这台机器")" ;;
        2) ask_until public "$(T "The public domain (as the proxy serves it)" "对外的域名（代理上配置的）")" "" valid_host "$(T "a host name such as plat.example.com" "请输入域名，例如 plat.example.com")"
           public=$(bare_host "$public"); public=${public%%:*}
           ask_port port "$(T "The proxy's public HTTPS port" "代理对外的 HTTPS 端口")" 443
           ask_port lport "$(T "The local port the proxy forwards to (plain HTTP and WebSocket)" "代理转发到的本机端口（明文 HTTP 和 WebSocket）")" 8080
           d0=$(docker0_ip)
           [ -z "$d0" ] && [ $method = docker ] && d0=172.17.0.1   # (Docker installed first: its default bridge)
           if [ -n "$d0" ]; then
               l1="$(T "On this machine, a program or in a Docker container (SafeLine, Nginx Proxy Manager, Traefik ...): the upstream is http://$d0:$lport" "这台机器上，普通程序或 Docker 容器里都行（例如雷池、Nginx Proxy Manager、Traefik）：上游填 http://$d0:$lport")"
           else
               l1="$(T "On this machine, a program (nginx, Caddy ...): the upstream is http://127.0.0.1:$lport (no Docker here)" "这台机器上，普通程序（nginx、Caddy 等）：上游填 http://127.0.0.1:$lport（这里没有 Docker）")"
           fi
           choose where "$(T "Where the proxy runs:" "代理在哪里运行：")" 1 "$l1" \
               "$(T "On another machine" "另一台机器上")" \
               "$(T "I give the address to listen on and the proxies to believe" "我自己填监听地址和信任的代理")"
           case $where in
               1) bind=${d0:-127.0.0.1}; trust=$(local_trust "$bind")
                  [ -n "$d0" ] && dim "$(T "$d0 is Docker's bridge: programs here and every container reach it, the internet does not" "$d0 是 Docker 的网桥地址：本机程序和任何容器都能访问，外网访问不到")"
                  if command -v nginx >/dev/null 2>&1; then   # (a convenience: the proxy here is nginx and it may write its site)
                      yesno "$(T "nginx is installed here: write its site for the platform (checked with nginx -t first)? No: you set up your proxy yourself" "这台机器装了 nginx：要帮你写好它的站点配置吗（先用 nginx -t 检查）？选否：你自己配置代理")" n && nginx=1
                  fi ;;
               2) ask_until pip "$(T "The proxy's IP address (as this machine sees it)" "代理的 IP 地址（这台机器看到的）")" "" valid_ip "$(T "an IP address" "请输入 IP 地址")"
                  bind=0.0.0.0; trust=$pip
                  warn "$(T "TCP $lport is then open on every address: let only $pip reach it (the firewall)" "这样 TCP $lport 在所有地址上监听：请用防火墙只允许 $pip 访问")" ;;
               3) ask_until bind "$(T "The address to listen on (an IP of this machine; 0.0.0.0 all)" "监听地址（这台机器的 IP；0.0.0.0 表示全部）")" "${d0:-127.0.0.1}" valid_ip "$(T "an IP address" "请输入 IP 地址")"
                  ask trust "$(T "The proxies to believe (IPs or CIDRs, comma-separated; empty: none)" "信任的代理（IP 或 CIDR，逗号分隔；留空：不信任）")" "$([ "$bind" = 0.0.0.0 ] || local_trust "$bind")" ;;
           esac
           if [ $nginx = 1 ]; then
               ask_file cert "$(T "The certificate for $public, for nginx (PEM, the full chain)" "$public 的证书，给 nginx 用（PEM，完整链）")"
               ask_file key "$(T "Its key file (PEM)" "私钥文件（PEM）")"
           fi ;;
        3) ask_until public "$(T "The host name on the certificate" "证书上的域名")" "" valid_host "$(T "a host name such as plat.example.com" "请输入域名，例如 plat.example.com")"
           public=$(bare_host "$public"); public=${public%%:*}
           ask_file cert "$(T "The certificate file (PEM, the full chain)" "证书文件（PEM，完整链）")"
           ask_file key "$(T "Its key file (PEM)" "私钥文件（PEM）")"
           ask_port port "$(T "TCP port (the web pages, signaling, the WS relay)" "TCP 端口（网页、信令、WS 中转）")" 443 ;;
        4) guess=$(curl -fsS --max-time 5 https://api.ipify.org 2>/dev/null || true)
           ask_until public "$(T "This machine's public IP or host name" "这台机器的公网 IP 或域名")" "$guess" valid_host "$(T "an IP address or a host name" "请输入 IP 或域名")"
           public=$(bare_host "$public"); devtls=1
           ask_port port "$(T "TCP port (the web pages, signaling, the WS relay)" "TCP 端口（网页、信令、WS 中转）")" 443 ;;
    esac
    ask_port udp "$(T "UDP port (the UDP relay; never through the proxy)" "UDP 端口（UDP 中转；不经过代理）")" 3478
    probe_port
    ask_port pudp "$(T "Second UDP port (the NAT probe, with the UDP relay's: YCode measures the computers' NAT)" "第二个 UDP 端口（NAT 探测，和 UDP 中转的端口一起：YCode 测电脑的 NAT）")" "$pudp"
    lp=${lport:-$port}
    u=$(port_user "$lp"); [ -n "$u" ] && [ "$u" != ycode-platform ] && [ "$u" != docker-proxy ] && warn "$(T "TCP $lp is in use by $u now: stop it, or choose another port" "TCP $lp 正被 $u 占用：先停掉它，或换一个端口")"
    step "$(T "The platform" "平台信息")"
    ask name "$(T "Its name (shown in YCode)" "平台名称（YCode 里显示）")" "${name:-ycode platform}"
    if { [ $method = linux ] && [ -f "$DATA/keys.json" ]; } || { [ $method = docker ] && has_docker && docker volume inspect ycode-platform >/dev/null 2>&1; }; then   # (the data of the way chosen)
        dim "$(T "This machine has a platform's data already: its keys and accounts are kept; no new administrator." "这台机器已经有平台数据：密钥和账号都保留，不再创建管理员。")"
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
    out "  $(T "as:" "方式：") $([ $method = docker ] && printf 'Docker %s' "$(image_of platform)" || T "a Linux service" "Linux 服务")"
    out "  $(T "address:" "地址：") https://${domain:-$public}$([ "$port" = 443 ] || printf ':%s' "$port")/  (UDP $udp, $pudp)"
    case $how in
        1) c="Let's Encrypt" ;;
        2) c=$(proxy_name)
           out "  $(T "listens on:" "本机监听：") $bind:$lport $(T "(plain HTTP: the proxy's upstream), the proxies believed:" "（明文 HTTP：代理的上游），信任的代理：") ${trust:-$(T "none" "无")}" ;;
        3) c="$cert" ;; 4) c="$(T "self-signed" "自签名")" ;;
    esac
    out "  $(T "certificate:" "证书：") $c"
    out "  $(T "name:" "名称：") $name"
    [ -n "$admin" ] && out "  $(T "administrator:" "管理员：") $admin"
    out "  $(T "sign-up:" "注册：") $sul"
    [ "${need_docker:-0}" = 1 ] && out "  $(T "also:" "另外：") $(T "Docker installed first (get.docker.com)" "先安装 Docker（get.docker.com）")"
    yesno "$(T "Install now?" "现在安装？")" y || { out "$(T "Nothing changed." "没有做任何修改。")"; exit 0; }
    mode=platform
}

proxy_name() {   # the proxy in front, for a person
    if [ $nginx = 1 ]; then printf '%s (%s)' "$(T "this machine's nginx, its site written" "这台机器的 nginx，写好站点配置")" "$cert"
    else T "your reverse proxy" "你的反向代理"; fi
}

wizard_relay() {
    STEPS=4
    wizard_method
    step "$(T "The platform it joins" "要加入的平台")"
    dim "$(T "In the platform's console: Relay servers -> Add: it shows the join token (pasting its whole install line works too)." "在平台控制台：中转服务器 -> 添加，会给出加入令牌（直接粘贴它给的整行安装命令也可以）。")"
    while :; do
        ask line "$(T "The platform's address, or the console's line" "平台地址，或控制台给的整行命令")" "${PLATFORM_BASE#https://}"
        case "$line" in *--token*|*YCP_JOIN=*)
            token=$(printf '%s' "$line" | sed -n -e 's/.*--token[ =]\([^ ]*\).*/\1/p' -e 's/.*YCP_JOIN=\([^ ]*\).*/\1/p' | head -1)
            r=$(printf '%s' "$line" | sed -n -e 's/.*--region[ =]\([^ ]*\).*/\1/p' -e 's/.*YCP_REGION=\([^ ]*\).*/\1/p' | head -1); [ -n "$r" ] && region=$r
            c=$(printf '%s' "$line" | sed -n 's/.*YCP_CONTROL=\([^ ]*\).*/\1/p')
            if [ -n "$c" ]; then line=$c; else line=$(printf '%s' "$line" | sed -n 's|.*curl[^h]*\(https\{0,1\}://[^/ ]*\).*|\1|p'); fi ;;
        esac
        h=$(bare_host "$line"); valid_host "$h" && break
        warn "$(T "an address such as plat.example.com" "请输入平台地址，例如 plat.example.com")"
    done
    control="wss://$h/node"
    case "$line" in http://*|ws://*) control="ws://$h/node" ;; esac
    api=$(printf '%s' "$control" | sed 's|^wss://|https://|; s|^ws://|http://|; s|/node$||')
    if curl -fksS --max-time 10 -o /dev/null "$api/healthz" 2>/dev/null; then good "$(T "reached $api" "已连通 $api")"
    else warn "$(T "$api does not answer now (it is tried again when the relay starts)" "$api 现在连不上（中转启动时会再试）")"; fi
    while [ -z "$token" ] || ! printf '%s' "$token" | grep -q '^[A-Za-z0-9_-]*\.[A-Za-z0-9_-]*$'; do
        [ -n "$token" ] && warn "$(T "a token looks like ID.SECRET" "令牌的格式是 ID.SECRET")"
        ask_secret token "$(T "The join token (not shown as typed)" "加入令牌（输入时不显示）")"
    done
    step "$(T "This relay server" "这台中转服务器")"
    guess=$(curl -fksS --max-time 10 "$api/api/whoami" 2>/dev/null | sed -n 's/.*"ip": *"\([^"]*\)".*/\1/p')
    case "$guess" in 127.*|::1|172.1[6-9].*|172.2[0-9].*|172.3[01].*) guess='' ;; esac   # (the proxy's own or Docker's bridge: a platform behind a proxy that does not say who)
    ask_until public "$(T "Its public IP or host name (as devices reach it)" "它的公网 IP 或域名（设备连它用的）")" "$guess" valid_host "$(T "an IP address or a host name" "请输入 IP 或域名")"
    ask region "$(T "Its region (a label in the console, optional)" "所在地区（控制台里显示的标签，可留空）")" "$region"
    ask_port port "$(T "TCP port (the WS relay)" "TCP 端口（WS 中转）")" 443
    ask_port udp "$(T "UDP port (the UDP relay)" "UDP 端口（UDP 中转）")" 3478
    u=$(port_user "$port"); [ -n "$u" ] && [ "$u" != ycode-platform ] && [ "$u" != docker-proxy ] && warn "$(T "TCP $port is in use by $u now" "TCP $port 正被 $u 占用")"
    step "$(T "Check and install" "确认并安装")"
    out "  $(T "as:" "方式：") $([ $method = docker ] && printf 'Docker %s' "$(image_of relay)" || T "a Linux service" "Linux 服务")"
    out "  $(T "platform:" "平台：") $api"
    out "  $(T "this server:" "本机：") $public  (TCP $port, UDP $udp)${region:+  $region}"
    [ "${need_docker:-0}" = 1 ] && out "  $(T "also:" "另外：") $(T "Docker installed first (get.docker.com)" "先安装 Docker（get.docker.com）")"
    yesno "$(T "Install now?" "现在安装？")" y || { out "$(T "Nothing changed." "没有做任何修改。")"; exit 0; }
    mode=relay
}

need_docker=0
if [ $interactive = 1 ]; then
    out ""
    bold "YCode platform $(T "installer" "安装向导")"
    choose l "Language / 语言" "$([ "$lang" = zh ] && echo 2 || echo 1)" "English" "中文"
    [ "$l" = 2 ] && lang=zh || lang=en
    out ""
    out "$(T "On this machine:" "这台机器上：")"
    out "  $(T "platform:" "平台：") $(state_of ycode-platform)"
    out "  $(T "relay server:" "中转服务器：") $(state_of ycode-relay)"
    out ""
    if installed ycode-platform || installed ycode-relay; then
        choose what "$(T "What to do:" "要做什么：")" 1 "$(T "Update (to this release; the settings and data kept)" "更新（到这个版本；保留设置和数据）")" \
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
           yesno "$(T "Remove it and its program? (the data stays)" "删除它和它的程序？（数据保留）")" n || exit 0
           uninstall=1 ;;
        5) exit 0 ;;
    esac
    out ""
fi

unit=ycode-platform; [ $mode = relay ] && unit=ycode-relay
if [ $proxy = 1 ]; then   # (the defaults behind a proxy: on this machine at Docker's bridge, else loopback; it believed)
    [ -n "$lport" ] || lport=8080
    if [ "$bind" = docker0 ]; then bind=$(docker0_ip); [ -n "$bind" ] || die "--bind docker0: there is no docker0 here"; fi
    [ -n "$bind" ] || { bind=$(docker0_ip); [ -n "$bind" ] || bind=127.0.0.1; }
    [ -n "$trust" ] || [ "$bind" = 0.0.0.0 ] || trust=$(local_trust "$bind")
fi
if [ $uninstall = 0 ] && [ $update = 0 ]; then   # (what is missing said before anything is downloaded)
    if [ $mode = platform ]; then [ -n "${domain:-$public}" ] || die "give --domain NAME (a certificate of its own) or --public HOST (or run it with no options on a terminal: it asks)"
    else [ -n "$token" ] || die "relay needs --token (the console's add relay server gives it)"; fi
    [ $nginx = 1 ] && { [ $proxy = 1 ] || die "--nginx goes with --behind-proxy"; [ -r "$cert" ] && [ -r "$key" ] || die "--nginx needs --cert and --key (the certificate nginx serves)"; command -v nginx >/dev/null || die "--nginx: nginx is not installed"; }
    [ $method = linux ] && ! has_systemd && die "no systemd here: use --docker (a container)"
fi
for t in curl sha256sum; do command -v $t >/dev/null || die "needs $t"; done

# ---- uninstalling ----
if [ $uninstall = 1 ]; then
    if ufw_active; then   # (the rule the installer added for a proxy in a container, if any)
        l=$(cat "$ETC/$unit.env" "$ETC/$unit-docker.sh" 2>/dev/null | sed -n 's/.*--listen \([0-9.]*\):\([0-9]*\).*/\1 \2/p' | head -1)
        [ -n "$l" ] && ufw delete allow from 172.16.0.0/12 to "${l% *}" port "${l#* }" proto tcp >/dev/null 2>&1 || true
    fi
    if docker_installed "$unit"; then
        docker rm -f "$unit" >/dev/null 2>&1 || true
        rm -f "$ETC/$unit-docker.sh" "$ETC/$unit.docker.env"
        if [ $mode = platform ]; then say "$(T "removed the container $unit (its data stays: docker volume rm ycode-platform deletes it)" "已删除容器 $unit（数据保留：docker volume rm ycode-platform 才会删除）")"
        else say "$(T "removed the container $unit" "已删除容器 $unit")"; fi
    fi
    if linux_installed "$unit"; then
        systemctl disable --now "$unit" 2>/dev/null || true
        rm -f "/etc/systemd/system/$unit.service" "$ETC/$unit.env"
        systemctl daemon-reload
        say "$(T "removed $unit (the data in $DATA is kept)" "已删除 $unit（$DATA 里的数据保留）")"
    fi
    linux_installed ycode-platform || linux_installed ycode-relay || rm -f "$BIN"
    exit 0
fi

# ---- Docker ----
docker_get() {   # Docker itself, by its official script
    say "$(T "installing Docker (get.docker.com) ..." "正在安装 Docker（get.docker.com）……")"
    curl -fsSL https://get.docker.com | sh >/tmp/ycode-docker-install.log 2>&1 || die "Docker did not install: /tmp/ycode-docker-install.log"
    systemctl enable --now docker >/dev/null 2>&1 || true
    has_docker || die "Docker installed but not running"
}
# docker_script UNIT IMAGE "docker run options" "the program's arguments": $ETC/UNIT-docker.sh, which (re)makes the container
docker_script() {
    mkdir -p "$ETC"; chmod 755 "$ETC"
    cat > "$ETC/$1-docker.sh" <<EOF
#!/bin/sh
# Made by ycode-platform's install.sh: $1 as a container. install.sh --update sets IMAGE to its release and runs this
# again (the data is in the volume, the settings in $ETC/$1.docker.env).
set -e
IMAGE=$2
docker pull "\$IMAGE" >/dev/null 2>&1 || docker image inspect "\$IMAGE" >/dev/null   # (offline: the one here)
docker rm -f $1 >/dev/null 2>&1 || true
docker run -d --name $1 --restart unless-stopped --env-file $ETC/$1.docker.env $3 "\$IMAGE" $4 >/dev/null
EOF
    chmod 700 "$ETC/$1-docker.sh"
}
get_image() {   # get_image IMAGE: here now, pulled or (offline) from before; false: why not in $why
    why=$(docker pull "$1" 2>&1 >/dev/null) || docker image inspect "$1" >/dev/null 2>&1
}
docker_logs_wait() {   # docker_logs_wait UNIT PATTERN SECONDS: true once its log has it
    i=0; while [ $i -lt "$3" ]; do docker logs "$1" 2>&1 | grep -q "$2" && return 0; i=$((i + 1)); sleep 1; done; return 1
}

if [ $update = 1 ]; then :; elif [ $method = docker ]; then
    if [ "$need_docker" = 1 ]; then
        docker_get
        if [ $proxy = 1 ] && [ "$bind" = 172.17.0.1 ]; then b=$(docker0_ip); [ -n "$b" ] && bind=$b; fi   # (its bridge as made)
    fi
    has_docker || die "Docker is not installed or not running (the wizard installs it: run with no options)"
    mkdir -p "$ETC"; chmod 755 "$ETC"
    umask 077
    if [ $mode = relay ]; then
        [ -n "$control" ] || { [ -n "$PLATFORM_BASE" ] && control=$(printf '%s' "$PLATFORM_BASE" | sed 's|^https://|wss://|; s|^http://|ws://|')/node; }
        [ -n "$control" ] || die "relay needs --control wss://PLATFORM/node"
        if [ -z "$public" ]; then
            api=$(printf '%s' "$control" | sed 's|^wss://|https://|; s|^ws://|http://|; s|/node$||')
            public=$(curl -fksS "$api/api/whoami" 2>/dev/null | sed -n 's/.*"ip": *"\([^"]*\)".*/\1/p')
            [ -n "$public" ] || die "could not tell this machine's public address: give --public"
        fi
        printf 'YCP_JOIN=%s\nYCP_CONTROL=%s\nYCP_PUBLIC=%s\nYCP_REGION=%s\n' "$token" "$control" "$public" "$region" > "$ETC/$unit.docker.env"
        get_image "$(image_of relay)" || die "no image $(image_of relay): $why"
        docker_script "$unit" "$(image_of relay)" "-p $port:443 -p $udp:3478/udp" "relay --listen :443 --port $port --udp :3478 --udp-port $udp --dev-tls"
        "$ETC/$unit-docker.sh" || die "the container did not start: docker logs $unit"
        if docker_logs_wait "$unit" "joined the platform" 30; then
            say "$(T "relay server running (Docker $(image_of relay)): joined $control as $public (open TCP $port and UDP $udp)" "中转服务器已运行（Docker $(image_of relay)）：已作为 $public 加入 $control（开放 TCP $port 和 UDP $udp）")"
        else say "$(T "the relay container started but has not joined yet: docker logs $unit" "中转容器已启动，但还没加入平台：docker logs $unit")"; fi
        exit 0
    fi
    host=${domain:-$public}
    : > "$ETC/$unit.docker.env"
    [ -n "$admin" ] && printf 'YCP_ADMIN=%s\n' "$admin" >> "$ETC/$unit.docker.env"
    [ -n "$domain" ] && printf 'YCP_DOMAIN=%s\n' "$domain" >> "$ETC/$unit.docker.env"
    probe_port
    # (the probe's port is the same inside: the platform tells it as it listens on it)
    dopts="-v ycode-platform:/data -p $udp:3478/udp -p $pudp:$pudp/udp"; listen=":443 --udp :3478 --probe-udp :$pudp"
    if [ $proxy = 1 ]; then   # (the host's network: it listens on $bind itself, as the service does; a published port would
        # be translated into Docker's default network, which Docker keeps apart from a proxy's own network)
        tls="--behind-proxy${trust:+ --trust-proxy $trust}"; dopts="-v ycode-platform:/data --network host"; listen="$bind:$lport --udp :$udp --probe-udp :$pudp"
    else
        dopts="$dopts -p $port:443"
        if [ -n "$domain" ]; then tls=""
        elif [ -n "$cert" ]; then
            mkdir -p "$ETC/tls"; install -m 600 "$cert" "$ETC/tls/tls.crt"; install -m 600 "$key" "$ETC/tls/tls.key"
            dopts="$dopts -v $ETC/tls:/tls:ro"; tls="--cert /tls/tls.crt --key /tls/tls.key"
        else tls="--dev-tls"; fi
    fi
    get_image "$(image_of platform)" || die "no image $(image_of platform): $why"
    docker_script "$unit" "$(image_of platform)" "$dopts" "serve --data /data --listen $listen --public $host --port $port --udp-port $udp --name $(q "$name") $tls${extra:+ $extra}"
    "$ETC/$unit-docker.sh" || die "the container did not start: docker logs $unit"
    link() { docker exec "$unit" /ycode-platform config --data /data --link 2>/dev/null; }
    dockered=1
fi

# ---- the program (a service) ----
get_program() {
    case "$(uname -m)" in
        x86_64|amd64) arch=amd64 ;;
        aarch64|arm64) arch=arm64 ;;
        *) die "no build for $(uname -m)" ;;
    esac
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
}

if [ $update = 1 ]; then   # what is installed, on this release, its settings as they were
    n=0; bad=0
    if linux_installed ycode-platform || linux_installed ycode-relay; then get_program; fi
    for u in ycode-platform ycode-relay; do
        k=platform; [ $u = ycode-relay ] && k=relay
        if linux_installed "$u"; then
            n=$((n + 1)); systemctl restart "$u" || true; sleep 2
            if systemctl is-active --quiet "$u"; then say "$u: $(T "restarted on" "已重启，版本") $("$BIN" version 2>/dev/null)"
            else bad=1; say "$u: $(T "did not start: journalctl -u $u" "没有起来：journalctl -u $u")"; fi
        elif docker_installed "$u"; then
            img=$(image_of $k); n=$((n + 1))
            if ! get_image "$img"; then   # (first: without it the container here, and its script, stay as they are)
                bad=1; say "$u: $(T "not updated, it runs on as it was: no image $img (try again later)" "没有更新，仍按原来的版本运行：拿不到镜像 $img（稍后再试）")"; say "  $why"; continue
            fi
            sed -i "s|^IMAGE=.*|IMAGE=$img|" "$ETC/$u-docker.sh"
            if "$ETC/$u-docker.sh"; then sleep 2; say "$u: $(T "the container made again on" "容器已用新镜像重建：") $img ($(docker inspect -f '{{.State.Status}}' "$u" 2>/dev/null))"
            else bad=1; say "$u: $(T "did not start: docker logs $u" "没有起来：docker logs $u")"; fi
        fi
    done
    [ $n -gt 0 ] || say "$(T "nothing installed here to update" "这里没有已安装的服务可更新")"
    exit $bad
fi

# ---- nginx in front (this machine's): its site, checked, reloaded ----
write_nginx() {
    ub=$bind; [ "$ub" = 0.0.0.0 ] && ub=127.0.0.1
    if [ -d /etc/nginx/conf.d ]; then conf=/etc/nginx/conf.d/ycode-platform.conf; link_to=''
    elif [ -d /etc/nginx/sites-available ]; then conf=/etc/nginx/sites-available/ycode-platform; link_to=/etc/nginx/sites-enabled/ycode-platform
    else die "nginx: no conf.d or sites-available folder under /etc/nginx"; fi
    [ -f "$conf" ] && cp -p "$conf" "$conf.bak.$(date +%Y%m%d%H%M%S)"
    cat > "$conf" <<EOF
# Made by ycode-platform's install.sh: HTTPS here, the platform on $ub:$lport behind it. WebSocket upgrades
# (/sig signaling, /relay the WS relay, /node relay servers) go through, kept open; the client's address is told
# (X-Forwarded-For: the platform believes it from $trust). UDP $udp and $pudp go to the platform directly, not here.
map \$http_upgrade \$ycode_connection_upgrade { default upgrade; '' close; }
server {
    listen $port ssl;
    listen [::]:$port ssl;
    server_name $public;
    ssl_certificate     $cert;
    ssl_certificate_key $key;
    client_max_body_size 8m;
    location / {
        proxy_pass http://$ub:$lport;
        proxy_http_version 1.1;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection \$ycode_connection_upgrade;
        proxy_set_header Host \$host;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-Proto https;
        proxy_buffering off;
        proxy_read_timeout 1h;
        proxy_send_timeout 1h;
    }
}
EOF
    [ -n "$link_to" ] && ln -sf "$conf" "$link_to"
    if ! nginx -t >/tmp/ycode-nginx-test.log 2>&1; then
        mv -f "$conf" "$conf.failed"; [ -n "$link_to" ] && rm -f "$link_to"
        cat /tmp/ycode-nginx-test.log >&2
        die "$(T "nginx refused the site (kept as $conf.failed); nothing else changed in nginx" "nginx 不接受这份配置（留在 $conf.failed）；nginx 的其他配置没动")"
    fi
    systemctl reload nginx 2>/dev/null || nginx -s reload
    say "$(T "nginx: $conf written, checked (nginx -t) and reloaded" "nginx：已写入 $conf，检查通过（nginx -t）并重新加载")"
}

# ---- through the proxy: what it must do, then checked from outside ----
proxy_steps() {   # what any reverse proxy in front must do (nginx written by us: done already)
    [ $nginx = 1 ] && return 0
    addr=https://$public$([ "$port" = 443 ] || printf ':%s' "$port")
    up=http://$([ "$bind" = 0.0.0.0 ] && printf '%s' "$(T "THIS-MACHINE" "本机地址")" || printf '%s' "$bind"):$lport
    say ""
    say "$(T "Now set up your reverse proxy (whatever it is):" "现在配置你的反向代理（不管是哪一种）：")"
    say "  1. $(T "a site for $addr with its certificate (HTTPS), everything forwarded to $up" "给 $addr 建一个站点，配好证书（HTTPS），所有请求转发到 $up")"
    say "  2. $(T "WebSocket upgrades passed (/sig signaling, /relay the WS relay, /node relay servers) and kept open: an idle timeout of an hour, not a minute" "转发 WebSocket 升级（/sig 信令、/relay WS 中转、/node 中转服务器）并保持连接：空闲超时设成一小时，不要一分钟")"
    say "  3. $(T "the client's address in X-Forwarded-For (the platform believes it only from $trust)" "把客户端地址放进 X-Forwarded-For（平台只信任来自 $trust 的）")"
    say "  4. $(T "if it protects too (a WAF, bot checks, challenges, rate limits): let these paths through, they are YCode's and relay servers' encrypted WebSocket and API calls, not browsers, and cannot answer a challenge:" "如果它还带防护（WAF、人机验证、挑战、频率限制）：放行下面这些路径。它们是 YCode 和中转服务器的加密 WebSocket 和接口调用，不是浏览器，答不了验证：")"
    say "     /sig  /relay  /node  /.well-known/ycode-platform.json  /api/link/  /api/whoami  /install.sh  /install/  /healthz"
    say "  5. $(T "UDP $udp and $pudp to this machine directly: a reverse proxy does not carry them" "UDP $udp 和 $pudp 直接到这台机器：反向代理不转 UDP")"
    say "  $(T "(examples for nginx and Caddy: docs/deploy.md, \"Behind a reverse proxy\")" "（nginx、Caddy 的配置示例见 docs/deploy.zh-CN.md 的“放在反向代理后面”）")"
}
proxy_check() {   # through the proxy, as YCode and a browser reach it: true when all is well
    addr=https://$public$([ "$port" = 443 ] || printf ':%s' "$port"); ok=1
    if [ "$(curl -fsS --max-time 10 "$addr/healthz" 2>/dev/null)" = ok ]; then good "$(T "the web: $addr answers" "网页：$addr 能访问")"
    else warn "$(T "$addr/healthz does not answer (the proxy's site, its upstream, the certificate?)" "$addr/healthz 访问不到（检查代理的站点、上游、证书）")"; ok=0; fi
    if curl -fsS --max-time 10 "$addr/.well-known/ycode-platform.json" 2>/dev/null | grep -q '"roots"'; then good "$(T "the platform's config for YCode" "给 YCode 的平台配置")"
    else warn "$(T "/.well-known/ycode-platform.json is not the platform's (blocked, or a challenge page?)" "/.well-known/ycode-platform.json 取不到（被拦截或换成了验证页？）")"; ok=0; fi
    ws=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' \
        -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' "$addr/sig" 2>/dev/null || true)
    if [ "$ws" = 101 ]; then good "$(T "WebSocket through the proxy (/sig)" "WebSocket 能穿过代理（/sig）")"
    else warn "$(T "the WebSocket upgrade on /sig got $ws, not 101 (turn WebSocket on, let /sig through)" "/sig 的 WebSocket 升级返回 $ws，不是 101（开启 WebSocket，放行 /sig）")"; ok=0; fi
    seen=$(curl -fsS --max-time 10 "$addr/api/whoami" 2>/dev/null | sed -n 's/.*"ip": *"\([^"]*\)".*/\1/p')
    case "$seen" in
        '') warn "$(T "/api/whoami does not answer" "/api/whoami 访问不到")"; ok=0 ;;
        127.*|::1) warn "$(T "the platform sees the proxy ($seen), not the client: the proxy must set X-Forwarded-For" "平台看到的是代理（$seen）而不是客户端：代理要设置 X-Forwarded-For")"; ok=0 ;;
        172.1[6-9].*|172.2[0-9].*|172.3[01].*|192.168.*|10.*)
            me=$(curl -fsS --max-time 5 https://api.ipify.org 2>/dev/null || true)
            if [ -n "$me" ] && [ "$seen" = "$me" ]; then good "$(T "the client's address comes through ($seen)" "客户端地址能传过来（$seen）")"
            else dim "$(T "from this machine the platform sees $seen: a check from here may pass Docker's address translation. Open $addr/api/whoami on another computer: it must show that computer's public IP" "从这台机器检查时平台看到的是 $seen：本机发出的请求可能经过了 Docker 的地址转换。请在另一台电脑上打开 $addr/api/whoami，显示的应是那台电脑的公网 IP")"; fi ;;
        *) good "$(T "the client's address comes through ($seen)" "客户端地址能传过来（$seen）")" ;;
    esac
    [ $ok = 1 ]
}

if [ "${dockered:-0}" = 0 ]; then
get_program

# ---- the user, the folders ----
id "$USER_" >/dev/null 2>&1 || useradd --system --home-dir "$DATA" --shell /usr/sbin/nologin "$USER_"
mkdir -p "$DATA" "$ETC"
chown "$USER_:$USER_" "$DATA" && chmod 700 "$DATA"
chmod 755 "$ETC"

unit_file() {   # unit_file <description> <ExecStart>
    cat > "/etc/systemd/system/$unit.service" <<EOF
[Unit]
Description=$1
After=network-online.target docker.service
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

# ---- the platform (a service) ----
host=${domain:-$public}
if [ $proxy = 1 ]; then tls="--behind-proxy${trust:+ --trust-proxy $trust}"
elif [ -n "$domain" ]; then tls="--domain $domain"
elif [ -n "$cert" ]; then
    install -o "$USER_" -m 600 "$cert" "$DATA/tls.crt" && install -o "$USER_" -m 600 "$key" "$DATA/tls.key"
    tls="--cert $DATA/tls.crt --key $DATA/tls.key"
else tls="--dev-tls"; [ $devtls = 1 ] || say "no --domain or --cert: a self-signed certificate (YCode works with it; browsers warn)"
fi
first=0
if [ ! -f "$DATA/keys.json" ]; then
    first=1
    runuser -u "$USER_" -- "$BIN" init --data "$DATA" --public "$host" --port "$port" --udp-port "$udp" --name "$name" >/dev/null
fi
lp=${lport:-$port}
probe_port
umask 077
printf 'YCP_ARGS=%s\n' "$tls --listen ${bind:+$bind}:$lp --udp :$udp --probe-udp :$pudp${extra:+ $extra}" > "$ETC/$unit.env"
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
link() { "$BIN" config --data "$DATA" --link 2>/dev/null; }
fi   # (a service)

# ---- up? then what to tell ----
lp=${lport:-$port}
hb=${bind:-127.0.0.1}; [ "$hb" = 0.0.0.0 ] && hb=127.0.0.1   # (where it listens, asked from here)
for i in $(seq 1 30); do
    [ -n "$domain" ] && curl -fsk -o /dev/null --resolve "$domain:$port:127.0.0.1" "https://$domain:$port/healthz" 2>/dev/null && break
    curl -fsk -o /dev/null "https://$hb:$lp/healthz" 2>/dev/null && break; curl -fs -o /dev/null "http://$hb:$lp/healthz" 2>/dev/null && break; sleep 1
done
if [ "${dockered:-0}" = 1 ] && [ -n "$admin" ]; then   # (the container logs the first administrator's password once)
    docker_logs_wait "$unit" "first administrator" 15 || true
    pw=$(docker logs "$unit" 2>&1 | sed -n 's/.*first administrator: .* password: \([^ ]*\).*/\1/p' | tail -1)
fi
if [ $nginx = 1 ]; then write_nginx; fi
addr=$host$([ "$port" = 443 ] || printf ':%s' "$port")
say ""
if [ "${dockered:-0}" = 1 ]; then say "$(T "ycode-platform is running" "ycode-platform 已在运行") (Docker $(image_of platform); docker logs $unit)"
else say "$(T "ycode-platform is running" "ycode-platform 已在运行") (systemctl status $unit)"; fi
say "  $(T "web:" "网页：") https://$addr/"
[ -n "${pw:-}" ] && say "  $(T "admin:" "管理员：") $admin  $(T "password:" "密码：") $pw  $(T "(shown this once: change it on the account page)" "（只显示这一次：请在账号页修改）")"
if [ "$tls" = "--dev-tls" ]; then   # (a self-signed certificate: YCode cannot fetch the config by the address; the link carries it)
    say "  $(T "in YCode (the computer to reach):" "在 YCode 里（要被连接的电脑）：") $(T "Settings > Devices & remote > This computer as a host > the platform: paste this link" "设置 > 设备与远程 > 本机作为主机 > 平台：粘贴这个链接")"
    say "    $(link)"
else
    say "  $(T "in YCode (the computer to reach):" "在 YCode 里（要被连接的电脑）：") $(T "Settings > Devices & remote > This computer as a host > the platform:" "设置 > 设备与远程 > 本机作为主机 > 平台：填") $addr"
fi
if [ $proxy = 1 ]; then
    say "  $(T "listens on $bind:$lp (plain HTTP, for the proxy); open UDP $udp and $pudp; keep a copy of the data (keys.json) somewhere offline" "监听 $bind:$lp（明文 HTTP，给代理）；开放 UDP $udp 和 $pudp；把数据（keys.json）另存一份到离线的地方")"
else
    say "  $(T "open TCP $port, UDP $udp and $pudp; keep a copy of the data (keys.json) somewhere offline" "开放 TCP $port、UDP $udp 和 $pudp；把数据（keys.json）另存一份到离线的地方")"
fi
if [ $proxy = 1 ]; then
    hb=$bind; [ "$hb" = 0.0.0.0 ] && hb=127.0.0.1
    if [ "$(curl -fsS --max-time 5 "http://$hb:$lp/healthz" 2>/dev/null)" = ok ]; then good "$(T "the platform serves http://$hb:$lp (the proxy's upstream)" "平台在 http://$hb:$lp 上服务（代理的上游）")"
    else warn "$(T "http://$hb:$lp/healthz does not answer here: the platform's log says why" "本机访问 http://$hb:$lp/healthz 没有回应：看平台的日志")"; fi
    case "$bind" in 127.*|0.0.0.0) ;; *)
        if ufw_active && ! ufw status 2>/dev/null | grep -q "$bind $lp/tcp"; then   # (ufw's deny-incoming also stops containers reaching this machine)
            rule="ufw allow from 172.16.0.0/12 to $bind port $lp proto tcp comment ycode-platform"
            if [ $interactive = 1 ] && yesno "$(T "ufw is on: a proxy in a container cannot reach $bind:$lp through it. Allow Docker's networks (172.16.0.0/12) to that port now?" "ufw 已启用：容器里的代理会被它拦住，访问不了 $bind:$lp。现在放行 Docker 网段（172.16.0.0/12）到这个端口？")" y; then
                $rule >/dev/null && good "$(T "ufw: $rule" "ufw：$rule")"
            else warn "$(T "ufw is on: a proxy in a container needs: $rule" "ufw 已启用：容器里的代理需要：$rule")"; fi
        fi ;;
    esac
    proxy_steps
    if [ $interactive = 1 ]; then
        while :; do
            out ""
            [ $nginx = 1 ] || { printf '%s' "$(T "When the proxy is set, press Enter to check it from outside (s: skip): " "代理配好以后按回车，从外面检查一遍（s 跳过）：")" >/dev/tty; IFS= read -r a </dev/tty || a=s; [ "$a" = s ] && break; }
            if proxy_check; then good "$(T "all good: YCode can use $addr" "都没问题：YCode 可以用 $addr 了")"; break; fi
            [ $nginx = 1 ] && break
        done
    elif [ $nginx = 1 ]; then proxy_check || true
    fi
fi

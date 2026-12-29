#!/bin/bash
# An update on real Linux machines, before a release is made: the last public release installed as its users did, then
# this checkout, made a release of here, brought in by its own `install.sh --update` (the release notes' "Updating").
# macOS with OrbStack (`orb`) only; needs Go, OpenSSL 3, Python 3 and the network (GitHub, GHCR, Docker Hub).
#
#   e2e/upgrade/run.sh [service] [docker]     as a systemd service, as containers (both by default, at the same time)
#
#   YCP_FROM=0.1.5    the release updated from (default: the last tag's)
#   YCP_TO=0.1.6      what this checkout is called (default: the next patch version)
#   YCP_ARCH=amd64    the machines' processor (default: this Mac's; amd64 on an Apple one runs under Rosetta)
#   YCP_KEEP=1        the machines stay (look inside: `orb -m ycp-upgrade-service-plat -u root`)
#
# Two virtual machines for each way, clones of ycp-upgrade-base, made for the run and deleted after it, whatever happens:
# ycp-upgrade-<way>-plat (the platform) and -relay (a relay server joined to it, which relays everything: the platform's
# own relay is off). Nothing else in OrbStack is touched: the containers are in the machines' own Docker, and the new
# images are built there.
# The release is signed with a key of this run's. Its public half is in the new install.sh, as the real one's is.
#
# Checked, on both sides of the update: the accounts, the computers (their numbers and owners), every setting, the
# platform's config and link, the files the installer wrote; the relay server not updated yet, on the new platform; then
# updated too. The computers are internal/server/live_test.go's. Exit status: 0 all passed. Logs: tmp/upgrade/.
set -u
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
W="$ROOT/tmp/upgrade"; P=ycp-upgrade
last=$(cd "$ROOT" && git describe --tags --abbrev=0 --match 'v[0-9]*' 2>/dev/null)
FROM=${YCP_FROM:-${last#v}}
TO=${YCP_TO:-$(awk -F. '{print $1"."$2"."$3+1}' <<<"$FROM")}
ARCH=${YCP_ARCH:-$(uname -m | sed 's/x86_64/amd64/')}
REPO=https://github.com/yaibest/ycode-platform
ME=me@example.com MEPW=secret-123 ADMIN=admin@example.com
parts=${*:-service docker}
fail=0 HTTPD=
for p in $parts; do case $p in service|docker) ;; *) echo "unknown part: $p"; exit 2 ;; esac; done

command -v orb >/dev/null || { echo "skip  upgrade: OrbStack (orb) not installed"; exit 0; }

machines() { local k; echo "$P-base"; for k in $parts; do echo "$P-$k-plat $P-$k-relay"; done; }
delete_machines() { local m; for m in $(machines); do orb list -q 2>/dev/null | grep -qx "$m" && orb delete -f "$m" >/dev/null 2>&1; done; }
cleanup() {
    touch "$W/stop"; [ -n "$HTTPD" ] && kill "$HTTPD" 2>/dev/null; wait 2>/dev/null
    if [ "${YCP_KEEP:-0}" = 1 ]; then echo "kept (orb delete -f each):" $(machines); else delete_machines; fi
}
trap cleanup EXIT
root() { local m=$1; shift; orb -m "$P-$kind-$m" -u root "$@"; }   # root <machine> <command...>
ip_of() { root "$1" sh -c "ip -4 -o addr show eth0 | awk '{print \$4}' | cut -d/ -f1"; }
ok() { echo "ok    $kind: $*"; }
bad() { echo "FAIL  $kind: $*"; fail=1; }
check() { local what=$1; shift; if "$@"; then ok "$what"; else bad "$what"; fi; }   # check "what" command...
giveup() { echo "FAIL  $*"; touch "$W/stop"; exit 1; }
stopped() { [ -e "$W/stop" ]; }   # (a part gave up, or the run was interrupted: nothing is tried again)
again() { local i; for i in $(seq 1 8); do stopped && return 1; "$@" && return 0; sleep 5; done; return 1; }   # (the network's, not what is tested)

# ---- the release of this checkout, served from this Mac at a path as GitHub's (install.sh reads the version in it) ----
rm -rf "$W" && mkdir -p "$W/www/releases/download/v$TO" "$W/src"
echo "--- $FROM -> $TO ($ARCH), logs in $W"
port=$(python3 -c 'import socket; s=socket.socket(); s.bind(("0.0.0.0",0)); print(s.getsockname()[1])')
NEW="http://host.orb.internal:$port/releases/download/v$TO"
openssl genpkey -algorithm ed25519 -out "$W/release.pem" 2>/dev/null
"$ROOT/deploy/build-release.sh" "$W/www/releases/download/v$TO" "$TO" "$W/release.pem" "$NEW" >"$W/build.log" 2>&1 || { cat "$W/build.log"; giveup "the release's build"; }
(cd "$ROOT" && go test -c -o "$W/live" ./internal/server) || giveup "the live test's build"
(cd "$ROOT" && git ls-files -co --exclude-standard | while read -r f; do [ -e "$f" ] && echo "$f"; done | tar cf - -T -) | tar xf - -C "$W/src"   # (what the images are built from)
(cd "$W/www" && exec python3 -m http.server "$port" --bind 0.0.0.0 >/dev/null 2>&1) &
HTTPD=$!

# a CA of this run's, which the machines trust, as a real certificate would be
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 2 -subj "/CN=$P CA" -keyout "$W/ca.key" -out "$W/ca.pem" >/dev/null 2>&1
cert_for() {   # cert_for <IP>: $D/plat.pem, $D/plat.key
    openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=$1" -keyout "$D/plat.key" -out "$D/plat.csr" >/dev/null 2>&1
    printf 'subjectAltName=IP:%s\nextendedKeyUsage=serverAuth\n' "$1" > "$D/plat.ext"
    openssl x509 -req -in "$D/plat.csr" -CA "$W/ca.pem" -CAkey "$W/ca.key" -set_serial "$RANDOM" -days 2 -extfile "$D/plat.ext" -out "$D/plat.pem" >/dev/null 2>&1
}

# ---- the platform's API, from this Mac ----
web() { curl -s --noproxy '*' --max-time 20 --cacert "$W/ca.pem" "$@"; }
api() {   # api <who> <path> [body]: GET, or POST with a body, as that login (who: admin or me)
    if [ $# = 3 ]; then web -b "$D/$1.jar" -H 'Content-Type: application/json' -H "X-CSRF: $(cat "$D/$1.csrf")" -d "$3" "$B/api$2"
    else web -b "$D/$1.jar" "$B/api$2"; fi
}
login() {   # login <who> <login> <password>
    web -c "$D/$1.jar" -H 'Content-Type: application/json' -d "{\"login\":\"$2\",\"password\":\"$3\"}" "$B/api/login" | field csrf > "$D/$1.csrf"
    [ -s "$D/$1.csrf" ]
}
field() { python3 -c 'import json,sys
v=json.load(sys.stdin)
for k in sys.argv[1].split("."): v=v[int(k)] if isinstance(v,list) else v.get(k,"")
print(v)' "$1" 2>/dev/null; }
live() {   # live <log> VAR=value...: a computer on the platform (live_test.go)
    local log="$D/$1.log"; shift
    (cd "$D" && env YCP_LIVE="$B" "$@" "$W/live" -test.run '^TestLive$' -test.v) > "$log" 2>&1
}
said() { sed -n "s/.*live: $2 //p" "$D/$1.log"; }
snapshot() {   # snapshot <dir>: what must be the same after the update
    mkdir -p "$D/$1"
    for x in settings plans accounts devices nodes regions groups invites; do api admin "/admin/$x" > "$D/$1/$x.json"; done
    api me /account > "$D/$1/account.json"
    web "$B/.well-known/ycode-platform.json" > "$D/$1/config.json"
}
cat > "$W/same.py" <<'PY'
# same.py BEFORE AFTER: everything in BEFORE's files is in AFTER's with the same value (what the time alone changes left
# out); prints what is new. Exit status 1: something was lost or changed.
import json, os, sys
MOVES = {"online", "last_seen", "seen", "since", "now", "allocs", "bytes", "logins", "period_end", "used", "app", "ip", "load", "counts",
         "sessions", "terminals", "version", "last_login"}
KEYS = ("id", "number", "level", "name")
bad, new = [], []
def walk(p, a, b):
    if isinstance(a, dict) and isinstance(b, dict):
        for k in a:
            if k in MOVES: continue
            if k not in b: bad.append(f"{p}.{k}: {a[k]!r} is gone")
            else: walk(f"{p}.{k}", a[k], b[k])
        new.extend(f"{p}.{k} = {json.dumps(b[k])}" for k in b if k not in a and k not in MOVES)
    elif isinstance(a, list) and isinstance(b, list):
        key = next((k for k in KEYS if a and all(isinstance(x, dict) and k in x for x in a + b)), None)
        if key:
            m = {x[key]: x for x in b}
            for x in a:
                if x[key] not in m: bad.append(f"{p}[{x[key]}] is gone")
                else: walk(f"{p}[{x[key]}]", x, m[x[key]])
            had = {x[key] for x in a}
            new.extend(f"{p}[{k}]" for k in m if k not in had)
        elif a != b: bad.append(f"{p}: {a!r} -> {b!r}")
    elif a != b: bad.append(f"{p}: {a!r} -> {b!r}")
for f in sorted(os.listdir(sys.argv[1])):
    a, b = (json.load(open(os.path.join(d, f))) for d in sys.argv[1:3])
    if not isinstance(a, dict) or "error" in a: bad.append(f"{f}: {a!r}")
    walk(f[:-5], a, b)
for x in new: print("      new:", x, flush=True)
for x in bad: print("      CHANGED:", x)
sys.exit(1 if bad else 0)
PY

# One machine is made and the others are its clones: OrbStack gives the list of images 15 s to come, and four asking for
# it at once are too slow for that.
base_machine() {
    local kind=base n="$P-base" try; mkdir -p "$W/base"
    echo "--- machines"
    for try in $(seq 1 40); do orb create -a "$ARCH" ubuntu:noble "$n" >"$W/base/create.log" 2>&1 && break; orb delete -f "$n" >/dev/null 2>&1
        grep -q "starting the container failed" "$W/base/create.log" && break; sleep 5; done   # (no network's failure: OrbStack here runs no machine of that processor)
    orb list -q | grep -qx "$n" || giveup "machine $n not made: $(tail -1 "$W/base/create.log")"
    again orb -m "$n" -u root sh -c "export DEBIAN_FRONTEND=noninteractive; apt-get update -qq && apt-get install -y -qq curl openssl ca-certificates iproute2" >"$W/base/apt.log" 2>&1 || giveup "packages on $n: $W/base/apt.log"
    orb -m "$n" -u root sh -c "cat > /usr/local/share/ca-certificates/$P.crt && update-ca-certificates" <"$W/ca.pem" >/dev/null 2>&1
    orb stop "$n" >/dev/null 2>&1
    for n in $(machines); do [ "$n" = "$P-base" ] || { orb clone "$P-base" "$n" && orb start "$n"; } >>"$W/base/clone.log" 2>&1 || giveup "machine $n not cloned: $(tail -1 "$W/base/clone.log")"; done
}
machine() {   # machine plat|relay: what the part needs in it (the network's failures tried again)
    local m=$1 img=platform
    [ "$kind" = docker ] || return 0
    again root $m sh -c "export DEBIAN_FRONTEND=noninteractive; apt-get install -y -qq docker.io docker-buildx" >"$D/apt-$m.log" 2>&1 || giveup "packages on $P-$kind-$m: $D/apt-$m.log"
    [ $m = relay ] && img=relay   # (the old image there before it is asked for; alpine is the backup's)
    again root $m docker pull -q "ghcr.io/yaibest/ycode-$img:$FROM" >"$D/pull-$m.log" 2>&1 || giveup "the image ycode-$img:$FROM: $(tail -1 "$D/pull-$m.log")"
    [ $m = relay ] || again root $m docker pull -q alpine >>"$D/pull-$m.log" 2>&1 || giveup "the image alpine"
}

# ---- one way of installing, from the start to the end ----
run_part() {   # run_part service|docker
    kind=$1; how=; D="$W/$1"; mkdir -p "$D"
    [ "$kind" = docker ] && how=--docker
    trap wait EXIT   # (nothing of this part goes on after it)
    ( machine plat ) & m=$!; ( machine relay ) || exit 1; wait $m || exit 1   # (they said why)
    [ "$kind" = docker ] && { build_images & built=$!; }
    PIP=$(ip_of plat); RIP=$(ip_of relay); B="https://$PIP"
    echo "platform $PIP, relay server $RIP"
    cert_for "$PIP"
    root plat sh -c 'cat > /root/plat.pem' <"$D/plat.pem"; root plat sh -c 'umask 077; cat > /root/plat.key' <"$D/plat.key"

    echo "--- $kind: $FROM installed, as its users did"
    # (--probe-port, its default: without it 0.1.3's to 0.1.5's install.sh stops before it makes the service)
    root plat sh -c "curl -fsSL $REPO/releases/download/v$FROM/install.sh | sh -s -- $how --probe-port 3479 --public $PIP --cert /root/plat.pem --key /root/plat.key --admin $ADMIN --name 'Upgrade test' --serve-args '--signup invite'" >"$D/install-plat.log" 2>&1
    local pw; pw=$(sed -n "s/.*admin: *$ADMIN *password: *\([^ ]*\).*/\1/p" "$D/install-plat.log")
    [ -n "$pw" ] && [ "$(version_of plat)" = "$FROM" ] || { tail -5 "$D/install-plat.log"; bad "$FROM did not install ($(version_of plat))"; return; }
    login admin "$ADMIN" "$pw" || { bad "the administrator's login on $FROM"; return; }
    fill || return
    ok "$FROM: installed; an account, a computer in it ($NUM), settings, a relay server joined ($RIP); a call relayed by it"
    # what the update must keep
    snapshot before
    files plat ycode-platform before; files relay ycode-relay before
    backup

    echo "--- $kind: the platform updated"
    [ "$kind" = docker ] && { missing_image; name_images; }
    root plat date +%s > "$D/since-plat"
    root plat sh -c "curl -fsSL $NEW/install.sh | sh -s -- --update" >"$D/update-plat.log" 2>&1
    rc=$?; check "install.sh --update: $(tail -1 "$D/update-plat.log")" test $rc = 0
    check "the platform is $TO" test "$(version_of plat)" = "$TO"
    for i in $(seq 1 60); do [ "$(web "$B/healthz")" = ok ] && break; sleep 0.5; done
    # the relay server is the old one still
    local t0=$SECONDS
    for i in $(seq 1 120); do [ "$(api admin /admin/nodes | field rows.0.online)" = True ] && break; sleep 0.5; done
    check "the relay server of $FROM joined the new platform by itself ($((SECONDS - t0)) s)" test "$(api admin /admin/nodes | field rows.0.online)/$(version_of relay)" = "True/$FROM"
    snapshot after
    check "the accounts, the computers and their owners, the settings, the plans, the config and its link are what they were" python3 "$W/same.py" "$D/before" "$D/after"
    files plat ycode-platform after
    check "the files the installer wrote are what they were" same_files plat
    check "the web sessions go on" test "$(api me /me | field user.login)" = "$ME"
    login admin "$ADMIN" "$pw"; check "the administrator logs in with the password they had" test $? = 0
    login me "$ME" "$MEPW"; check "the account logs in with the password it had" test $? = 0
    live old-host YCP_LIVE_HOST=box YCP_LIVE_NUMBER="$NUM" YCP_LIVE_RELAY="$RIP"
    check "the computer logs in with the keys and the number it had ($NUM), its owner the same, a call relayed by the relay server of $FROM" test "$?/$(said old-host owner)" = "0/$UID_ME"
    models
    calm plat ycode-platform

    echo "--- $kind: the relay server updated"
    root relay date +%s > "$D/since-relay"
    root relay sh -c "curl -fsSL $NEW/install.sh | sh -s -- --update" >"$D/update-relay.log" 2>&1
    rc=$?; check "install.sh --update: $(tail -1 "$D/update-relay.log")" test $rc = 0
    check "the relay server is $TO" test "$(version_of relay)" = "$TO"
    sleep 2
    for i in $(seq 1 120); do [ "$(api admin /admin/nodes | field rows.0.online)" = True ] && break; sleep 0.5; done
    files relay ycode-relay after
    check "its files are what they were" same_files relay
    live new-relay YCP_LIVE_HOST=box YCP_LIVE_NUMBER="$NUM" YCP_LIVE_RELAY="$RIP"
    check "a call relayed by it" test $? = 0
    calm relay ycode-relay
    [ "$kind" = docker ] && by_hand
    fresh
}

# fresh: $TO on a machine with nothing on it (the data gone too): the release's install line, then the wizard
fresh() {
    local pw say
    echo "--- $kind: $TO installed anew"
    wipe
    root plat sh -c "curl -fsSL $NEW/install.sh | sh -s -- $how --public $PIP --cert /root/plat.pem --key /root/plat.key --admin $ADMIN" >"$D/fresh.log" 2>&1
    pw=$(sed -n "s/.*admin: *$ADMIN *password: *\([^ ]*\).*/\1/p" "$D/fresh.log")
    login admin "$ADMIN" "$pw"; check "the install line: running, its administrator logs in" test "$?/$(version_of plat)" = "0/$TO"
    wipe
    # English; the platform; as; a self-signed certificate; the address; TCP, UDP and the probe's port; the name; the administrator; sign-up; go
    say=$([ "$kind" = docker ] && echo 2 || echo 1)
    printf '1\n1\n%s\n4\n%s\n\n\n\n\n%s\n1\ny\n' "$say" "$PIP" "$ADMIN" | root plat sh -c "cat > /root/answers; curl -fsSL -o /root/install.sh $NEW/install.sh; script -qec 'sh /root/install.sh' /dev/null </root/answers" >"$D/wizard.log" 2>&1
    check "the wizard: running, the administrator's password shown" test "$(grep -c "admin: *$ADMIN *password: *[^ ]" "$D/wizard.log")/$(web -k "$B/healthz")/$(version_of plat)" = "1/ok/$TO"
}
wipe() {   # (what is asked of the person who means it: the data removed by hand)
    root plat sh -c "curl -fsSL $NEW/install.sh | sh -s -- --uninstall; $([ "$kind" = docker ] && echo docker volume rm ycode-platform || echo rm -rf /var/lib/ycode-platform)" >>"$D/wipe.log" 2>&1
}

# fill: what a platform in use has; the computer's number and the account's id in NUM and UID_ME
fill() {
    local line
    api admin /admin/accounts "{\"login\":\"$ME\",\"name\":\"Me\",\"password\":\"$MEPW\"}" > "$D/account.json"
    login me "$ME" "$MEPW" || { bad "the account on $FROM: $(cat "$D/account.json")"; return 1; }
    UID_ME=$(api me /me | field user.id)
    api admin /admin/settings '{"signup":"off"}' >/dev/null
    api admin /admin/settings/punch '{"brute_off":true}' >/dev/null
    api admin /admin/settings/smtp '{"host":"mail.example.com","port":587,"user":"u","pass":"p","from":"plat@example.com","tls":"starttls"}' >/dev/null
    api admin /admin/plans '{"level":0,"name":"Basic","monthly_bytes":2000000000,"relay_kbps":256,"max_hosts":3,"public":true}' >/dev/null
    api admin /admin/plans '{"level":2,"name":"Pro","monthly_bytes":50000000000,"relay_kbps":8000,"max_hosts":10,"public":true}' >/dev/null
    api admin "/admin/accounts/$(api admin /me | field user.id)/subscription" '{"level":2,"note":"test"}' >/dev/null
    api admin /admin/local-relay '{"mode":"off"}' >/dev/null
    api admin /admin/invites '{"uses":3,"days":30}' >/dev/null
    line=$(api admin /admin/nodes '{"name":"edge","region":"lab"}' | field linux)
    root relay sh -c "$line $how" >"$D/install-relay.log" 2>&1
    grep -q "relay server running" "$D/install-relay.log" && [ "$(version_of relay)" = "$FROM" ] || { tail -5 "$D/install-relay.log"; bad "the relay server of $FROM ($(version_of relay))"; return 1; }
    live enrol YCP_LIVE_HOST=box YCP_LIVE_LOGIN=$ME YCP_LIVE_PASSWORD=$MEPW YCP_LIVE_RELAY="$RIP" || { tail -5 "$D/enrol.log"; bad "a computer on $FROM"; return 1; }
    NUM=$(said enrol number)
    api me "/account/devices/$NUM/rename" '{"name":"My box"}' >/dev/null
    api me /account | grep -q '"My box"' || { bad "the computer is not the account's"; return 1; }
}

# models: each model's config, and a computer of the yremote one
models() {
    local n
    check "/.well-known/ycode-platform.json is ycode's, as it was" cmp -s "$D/before/config.json" "$D/after/config.json"
    web "$B/.well-known/ycode-platform.json?model=yremote" > "$D/yremote.json"
    check "?model=yremote is yremote's: the same platform, a credential of its own" python3 -c 'import json,sys
y,r=(json.load(open(f)) for f in sys.argv[1:])
assert y["model"]=="ycode" and r["model"]=="yremote" and r["model_cred"] and r["model_cred"]!=y["model_cred"]
assert all(y[k]==r[k] for k in y if k not in ("model","model_cred"))' "$D/after/config.json" "$D/yremote.json"
    live yremote YCP_LIVE_HOST=viewer YCP_LIVE_MODEL=yremote YCP_LIVE_LOGIN=$ME YCP_LIVE_PASSWORD=$MEPW YCP_LIVE_RELAY="$RIP"
    n=$?
    check "a yremote computer enrols ($(said yremote number)), joins the account and is relayed" test "$n/$(api admin "/admin/devices?q=$(said yremote number)" | field rows.0.model)" = 0/yremote
}

# ---- what differs between a service and a container ----
version_of() {
    if [ "$kind" = docker ]; then root "$1" docker exec "$(name_on "$1")" /ycode-platform version 2>/dev/null
    else root "$1" ycode-platform version 2>/dev/null; fi
}
name_on() { [ "$1" = relay ] && echo ycode-relay || echo ycode-platform; }
files() {   # files <machine> <unit> before|after: the settings and how it is run, with owners and modes
    root "$1" sh -c "cd / && for f in \$(find etc/ycode-platform etc/systemd/system/$2.service -type f 2>/dev/null | sort); do stat -c '%A %U:%G %n' \$f; cat \$f; done" 2>/dev/null >"$D/files-$1.$3"
    [ "$kind" = docker ] || [ "$1" = relay ] || root plat sh -c 'stat -c "%A %U:%G %n" /var/lib/ycode-platform /var/lib/ycode-platform/*.json' >>"$D/files-$1.$3"
}
same_files() {   # (a container's script names the new image: that line only)
    diff <(sed "s|^\(IMAGE=.*\):$FROM\$|\1:$TO|" "$D/files-$1.before") "$D/files-$1.after"
}
backup() {   # docs/deploy.md "Backups"
    if [ "$kind" = docker ]; then root plat sh -c 'cd /root && docker run --rm -v ycode-platform:/data -v "$PWD":/b alpine tar czf /b/backup.tgz -C /data .' >"$D/backup.log" 2>&1
    else root plat tar czf /root/backup.tgz -C /var/lib ycode-platform >"$D/backup.log" 2>&1; fi
    check "the backup of docs/deploy.md has the keys and the accounts" test "$(root plat tar tzf /root/backup.tgz | grep -cE '/(keys|state).json$')" = 2
}
calm() {   # calm <machine> <unit>: running, not started again and again, nothing wrong in its log since the update
    local st
    if [ "$kind" = docker ]; then
        st=$(root "$1" docker inspect -f '{{.State.Status}} {{.RestartCount}}' "$2"); root "$1" docker logs "$2" >"$D/log-$1.log" 2>&1
    else
        st=$(root "$1" systemctl show -p ActiveState,NRestarts --value "$2" | sort -r | tr '\n' ' ' | sed 's/^active/running/; s/ $//')
        root "$1" journalctl -u "$2" --since "@$(cat "$D/since-$1")" --no-pager -o cat >"$D/log-$1.log"
    fi
    check "$2 runs ($st restarts), nothing wrong in its log" test "$st/$(grep -ciE 'panic|fatal|error|failed|refused|bad key' "$D/log-$1.log")" = "running 0/0"
}
build_images() {   # both images as release.yml makes them, under names of the run's (from the start, beside the rest)
    local i
    (cd "$W/src" && COPYFILE_DISABLE=1 tar cf - --no-xattrs .) | root plat sh -c 'rm -rf /root/src && mkdir /root/src && tar xf - -C /root/src'
    for i in platform relay; do
        again root plat docker buildx build --progress plain --load --target $i --build-arg VERSION="$TO" -t "$P-$i" /root/src >"$D/image-$i.log" 2>&1 || { tail -5 "$D/image-$i.log"; giveup "the image $i"; }
    done
}
name_images() {   # the names a release gives them, each on its machine
    wait $built || exit 1
    root plat sh -c "docker tag $P-platform ghcr.io/yaibest/ycode-platform:$TO && docker tag $P-relay ghcr.io/yaibest/ycode-relay:$TO"
    # (by a file on this Mac, which the machines see at its own path: through orb's pipes it came cut short once)
    root plat sh -c "docker save -o /root/relay.tar ghcr.io/yaibest/ycode-relay:$TO && cp /root/relay.tar '$D/relay.tar'"
    again root relay docker load -i "$D/relay.tar" >"$D/image-load.log" 2>&1 || giveup "the relay's image: $(cat "$D/image-load.log")"
}
missing_image() {   # the image not there yet (a release's files are out before its images are pushed): nothing is changed
    local out rc
    out=$(root plat sh -c "curl -fsSL $NEW/install.sh | sh -s -- --update" 2>&1); rc=$?
    echo "$out" > "$D/update-early.log"
    files plat ycode-platform early
    check "--update with no image to get says so and leaves $FROM running (exit $rc)" test "$rc/$(version_of plat)/$(cmp "$D/files-plat.before" "$D/files-plat.early" && echo same)" = "1/$FROM/same"
}
by_hand() {   # a container made by hand (docs/deploy.md "With Docker"), updated by hand: the new image, the same line
    local run="docker run -d --name byhand -v byhand:/data -p 9443:443 -e YCP_PUBLIC=$PIP -e YCP_DEV_TLS=1 -e YCP_ADMIN=$ADMIN ghcr.io/yaibest/ycode-platform" c0 c1
    byhand_config() { for i in $(seq 1 40); do web -k "https://$PIP:9443/.well-known/ycode-platform.json${1:-}" && break; sleep 0.5; done; }
    root plat sh -c "$run:$FROM" >/dev/null 2>&1; c0=$(byhand_config)
    root plat sh -c "docker rm -f byhand && $run:$TO" >/dev/null 2>&1; c1=$(byhand_config)
    check "a container made by hand, made again on the new image: the same platform, yremote served" \
        test -n "$c0" -a "$c0" = "$c1" -a "$(byhand_config '?model=yremote' | field model)" = yremote
}

delete_machines   # (a kept run's)
base_machine
pids=
for p in $parts; do ( run_part "$p"; exit $fail ) & pids="$pids $!"; done
for p in $pids; do wait $p || fail=1; done
[ $fail = 0 ] && echo "upgrade $FROM -> $TO: all passed" || echo "upgrade $FROM -> $TO: FAILED (logs in $W)"
exit $fail

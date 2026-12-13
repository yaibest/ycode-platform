#!/bin/sh
# End to end: the real libnpf (built here from its sources) against this
# platform on 127.0.0.1. One command:
#
#   e2e/run.sh                      everything (the UDP relay; restart; share code)
#   E2E_RELAY=ws e2e/run.sh         the WS relay only (no UDP relay configured)
#   E2E_LOG=1 e2e/run.sh            libnpf's log lines on stderr too
#
# LIBNPF_SRC: libnpf's source tree (0.9.28), default ycode's vendored copy.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
top=$(dirname "$here")
build=$here/build
LIBNPF_SRC=${LIBNPF_SRC:-/Volumes/WorkSpace/Projects/Idea/ycode/sources/libnpf}
mkdir -p "$build"

echo "== libnpf ($LIBNPF_SRC)"
cmake -S "$LIBNPF_SRC" -B "$build/libnpf" -DCMAKE_BUILD_TYPE=RelWithDebInfo -DNPF_PORTMAP=OFF > "$build/cmake.log" 2>&1 \
    || { tail -20 "$build/cmake.log"; exit 1; }
cmake --build "$build/libnpf" -j8 --target npf_common > "$build/build.log" 2>&1 || { tail -20 "$build/build.log"; exit 1; }

echo "== the platform and the test program"
(cd "$top" && go build ${E2E_RACE:+-race} -o "$build/ycode-platform" ./cmd/ycode-platform)
# static, with libnpf's internals: the test turns libnpf's VPN bypass off (e2e.c no_bypass)
L="$build/libnpf"
cc -std=c99 -Wall -Wextra -O1 -DE2E_MODULE -I"$LIBNPF_SRC/include" "$here/e2e.c" "$L/libnpf_common.a" "$L/libanliu.a" \
    "$L/libnpf_mbedtls.a" "$L/libmonocypher.a" -lpthread -lm -o "$build/e2e"

work=$(mktemp -d "$build/run.XXXXXX")
free_port() { python3 -c 'import socket,sys; s=socket.socket(socket.AF_INET, getattr(socket,"SOCK_"+sys.argv[1])); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])' "$1"; }
tport=$(free_port STREAM)
uport=$(free_port DGRAM)
if [ "${E2E_RELAY:-udp}" = ws ]; then uport=0; fi
"$build/ycode-platform" init --data "$work/platform" --name "e2e" --public 127.0.0.1 --port "$tport" --udp-port "$uport"

share_owner=true
[ -z "${E2E_ACCOUNT-owner@example.com}" ] && share_owner=false
udp_arg=""
# E2E_UDP_BIND=0.0.0.0: the relay on the wildcard address (replies from each packet's destination)
[ "$uport" != 0 ] && udp_arg="--udp ${E2E_UDP_BIND:-127.0.0.1}:$uport"
cat > "$work/start.sh" <<EOF
#!/bin/sh
"$build/ycode-platform" serve --data "$work/platform" --listen 127.0.0.1:$tport $udp_arg --dev-tls \
    --share-needs-owner=$share_owner >> "$work/platform.log" 2>&1 &
echo \$! > "$work/pid"
i=0; while ! nc -z 127.0.0.1 $tport 2>/dev/null; do i=\$((i+1)); [ \$i -gt 100 ] && exit 1; sleep 0.1; done
EOF
cat > "$work/restart.sh" <<EOF
#!/bin/sh
kill \$(cat "$work/pid"); while kill -0 \$(cat "$work/pid") 2>/dev/null; do sleep 0.1; done
echo "---- restart ----" >> "$work/platform.log"
"$build/ycode-platform" serverlist --data "$work/platform" >> "$work/platform.log" 2>&1
sleep 1
exec "$work/start.sh"
EOF
chmod +x "$work/start.sh" "$work/restart.sh"
# the defaults: ycode's policy (share codes need an owner; the host logs in to an
# account through a by_login module); E2E_ACCOUNT= (empty) runs without accounts
export E2E_ACCOUNT=${E2E_ACCOUNT-owner@example.com}
if [ -n "$E2E_ACCOUNT" ]; then
    export E2E_BY_LOGIN=${E2E_BY_LOGIN-1}
    export E2E_PASSWORD=${E2E_PASSWORD:-owner-password-1}
    "$build/ycode-platform" account add --data "$work/platform" --login "$E2E_ACCOUNT" --password "$E2E_PASSWORD"
fi
"$work/start.sh"
trap 'kill $(cat "$work/pid") 2>/dev/null || true' EXIT INT TERM

cfg=$("$build/ycode-platform" config --data "$work/platform")
field() { printf '%s' "$cfg" | python3 -c 'import json,sys; c=json.load(sys.stdin); v=c[sys.argv[1]]; print(v[0] if isinstance(v,list) else v)' "$1"; }
export E2E_ROOT=$(field roots) E2E_LIST=$(field serverlist) E2E_MODEL_CRED=$(field model_cred)
export E2E_DIR="$work" E2E_RESTART=${E2E_RESTART:-$work/restart.sh} E2E_SHARE=${E2E_SHARE:-1} E2E_BRIDGE=${E2E_BRIDGE:-1} E2E_DEV_RESTART=${E2E_DEV_RESTART:-1}
[ "$uport" != 0 ] && export E2E_SWITCH=${E2E_SWITCH:-127.0.0.1:$uport}

echo "== e2e (platform on 127.0.0.1:$tport, udp relay ${uport}, data $work)"
set +e
"$build/e2e"
rc=$?
set -e
echo "== platform log: $work/platform.log"
grep -E "login:|enroll:|call |account|restart" "$work/platform.log" | sed 's/^/   /' | tail -40
exit $rc

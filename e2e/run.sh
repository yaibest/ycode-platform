#!/bin/sh
# End to end: the real libnpf (built here from its sources) against this
# platform on 127.0.0.1. One command:
#
#   e2e/run.sh                      everything (the UDP relay; restart; share code)
#   E2E_RELAY=ws e2e/run.sh         the WS relay only (no UDP relay configured)
#   E2E_LOG=1 e2e/run.sh            libnpf's log lines on stderr too
#   E2E_FORCE="S3" e2e/run.sh       the hard-side strategies forced in the hole punching part (default S3 S2; "" none)
#
# It needs git, cmake, a C compiler, go, python3 and nc, and nothing beside this checkout.
#
# LIBNPF_SRC: libnpf's source tree, default the commit fixed in e2e/deps.sh (0.9.28 with ycode's patches: what the
# clients run), fetched into e2e/build/src; give a client's working copy (ycode/third_party/libnpf) to test a libnpf
# being changed. It has no Monocypher of its own: built inside e2e/libnpf (MONOCYPHER_SRC, default the one beside
# LIBNPF_SRC, else deps.sh's) as ycode embeds it. A tree with its own (upstream's sources/libnpf) is built by itself.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
top=$(dirname "$here")
build=$here/build
for tool in git cmake cc go python3 nc; do
    command -v "$tool" > /dev/null || { echo "e2e: $tool is needed and not installed" >&2; exit 1; }
done
mkdir -p "$build"
. "$here/deps.sh"

echo "== libnpf ($LIBNPF_SRC)"
# a build directory for each source tree: CMake's cache keeps paths into the tree it was made for (NPF_ANLIU_DIR)
L="$build/libnpf-$(printf '%s\n' "$LIBNPF_SRC" "$MONOCYPHER_SRC" | cksum | cut -d' ' -f1)"
if [ -d "$LIBNPF_SRC/third_party/monocypher" ]; then
    cmake -S "$LIBNPF_SRC" -B "$L" -DCMAKE_BUILD_TYPE=RelWithDebInfo -DNPF_PORTMAP=OFF > "$build/cmake.log" 2>&1 \
        || { tail -20 "$build/cmake.log"; exit 1; }
else
    cmake -S "$here/libnpf" -B "$L" -DCMAKE_BUILD_TYPE=RelWithDebInfo -DLIBNPF_SRC="$LIBNPF_SRC" \
        -DMONOCYPHER_SRC="$MONOCYPHER_SRC" > "$build/cmake.log" 2>&1 || { tail -20 "$build/cmake.log"; exit 1; }
fi
cmake --build "$L" -j8 --target npf_common npf_mbedtls monocypher anliu > "$build/build.log" 2>&1 \
    || { tail -20 "$build/build.log"; exit 1; }
lib() { find "$L" -name "lib$1.a" | head -1; }

echo "== the platform and the test program"
(cd "$top" && go build ${E2E_RACE:+-race} -o "$build/ycode-platform" ./cmd/ycode-platform)
# static, with libnpf's internals: the test turns libnpf's VPN bypass off (e2e.c no_bypass), and checks the probe
# packets the platform's Go tests made (internal/npf/testdata/vectors_probe.h) with libnpf's own code
cc -std=c99 -Wall -Wextra -O1 -DE2E_MODULE -I"$LIBNPF_SRC/include" -I"$top/internal/npf/testdata" "$here/e2e.c" \
    "$(lib npf_common)" "$(lib anliu)" "$(lib npf_mbedtls)" "$(lib monocypher)" -lpthread -lm -o "$build/e2e"

work=$(mktemp -d "$build/run.XXXXXX")
# The platform's ports: free ones, below those the system gives out by itself (Linux from 32768, macOS from 49152). They
# are bound again at each restart, while the nodes run and open sockets: one of the system's could be theirs by then.
set -- $(python3 - <<'PY'
import random, socket
out = []
for p in random.sample(range(20000, 32000), 1000):
    try:
        for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
            with socket.socket(socket.AF_INET, kind) as s:
                s.bind(("0.0.0.0", p))
    except OSError:
        continue
    out.append(p)
    if len(out) == 4:
        break
print(*out)
PY
)
[ $# = 4 ] || { echo "e2e: no free ports" >&2; exit 1; }
tport=$1 uport=$2 pport=$3 e3port=$4
if [ "${E2E_RELAY:-udp}" = ws ]; then uport=0; fi
"$build/ycode-platform" init --data "$work/platform" --name "e2e" --public 127.0.0.1 --port "$tport" --udp-port "$uport"

share_owner=true
[ -z "${E2E_ACCOUNT-owner@example.com}" ] && share_owner=false
udp_arg=""
# E2E_UDP_BIND=0.0.0.0: the relay on the wildcard address (replies from each packet's destination)
# the NAT probe: E1 on the UDP relay's port, E2 on its own (none without a UDP relay)
probe_arg="--probe-udp -"
[ "$uport" != 0 ] && udp_arg="--udp ${E2E_UDP_BIND:-127.0.0.1}:$uport" && probe_arg="--probe-udp ${E2E_UDP_BIND:-127.0.0.1}:$pport"
cat > "$work/start.sh" <<EOF
#!/bin/sh
"$build/ycode-platform" serve --data "$work/platform" --listen 127.0.0.1:$tport $udp_arg $probe_arg --dev-tls \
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
    # the free level without a relay rate: the test's calls follow each other within a minute, past the account's
    # free starts (30 s a minute), and its 256 KB bursts would then crawl at the free level's 128 kbps
    python3 - "$work/platform/state.json" <<'PY'
import json, sys
p = sys.argv[1]
s = json.load(open(p))
s.setdefault("plans", {})["0"] = {"level": 0, "name": "e2e", "monthly_bytes": 0, "relay_kbps": 0, "max_hosts": 0}
json.dump(s, open(p, "w"))
PY
fi
"$work/start.sh"
trap 'kill $(cat "$work/pid") 2>/dev/null || true' EXIT INT TERM

cfg=$("$build/ycode-platform" config --data "$work/platform")
field() { printf '%s' "$cfg" | python3 -c 'import json,sys; c=json.load(sys.stdin); v=c[sys.argv[1]]; print(v[0] if isinstance(v,list) else v)' "$1"; }
export E2E_ROOT=$(field roots) E2E_LIST=$(field serverlist) E2E_MODEL_CRED=$(field model_cred)
export E2E_DIR="$work" E2E_RESTART=${E2E_RESTART:-$work/restart.sh} E2E_SHARE=${E2E_SHARE:-1} E2E_BRIDGE=${E2E_BRIDGE:-1} E2E_DEV_RESTART=${E2E_DEV_RESTART:-1}
[ "$uport" != 0 ] && export E2E_SWITCH=${E2E_SWITCH:-127.0.0.1:$uport} E2E_PROBE=1

echo "== e2e (platform on 127.0.0.1:$tport, udp relay ${uport}, data $work)"
set +e
"$build/e2e"
rc=$?
set -e

# hole punching (E2E_P2P=0 skips it): the platform again with the test switches (--test-one-host: loopback counts
# as a LAN; --test-probe-e3: a third probe endpoint on this host, the nodes measure EIM instead of UNKNOWN), two
# nodes with test_one_host call each other and go direct. Without the switches (above) every call stays on the relay.
if [ "$uport" != 0 ] && [ "${E2E_P2P:-1}" != 0 ] && [ $rc = 0 ]; then
    kill $(cat "$work/pid"); while kill -0 $(cat "$work/pid") 2>/dev/null; do sleep 0.1; done
    echo "---- hole punching: --test-one-host --test-probe-e3 ----" >> "$work/platform.log"
    sed "s|--dev-tls|--dev-tls --test-one-host --test-probe-e3 ${E2E_UDP_BIND:-127.0.0.1}:$e3port|" "$work/start.sh" > "$work/start-p2p.sh"
    sh "$work/start-p2p.sh"
    echo "== e2e hole punching (E3 on $e3port)"
    set +e
    E2E_P2P=1 E2E_CALLS="$work/platform/calls.jsonl" "$build/e2e"
    rc=$?
    set -e
    # the hard-side strategies (E2E_FORCE, default S3 S2; "" none), each forced on the platform (--test-force-strategy,
    # TESTS ONLY): loopback makes no hard NAT, so this checks a well-formed round of each that libnpf takes and runs
    # (the caller opens the sockets, the callee sprays; it punches by the candidates' probes) and its numbers' limits
    for strat in ${E2E_FORCE-S3 S2}; do
        [ $rc = 0 ] || break
        kill $(cat "$work/pid"); while kill -0 $(cat "$work/pid") 2>/dev/null; do sleep 0.1; done
        echo "---- hole punching: --test-force-strategy $strat ----" >> "$work/platform.log"
        sed "s|--test-one-host|--test-one-host --test-force-strategy $strat|" "$work/start-p2p.sh" > "$work/start-force.sh"
        sh "$work/start-force.sh"
        echo "== e2e hole punching, $strat forced"
        set +e
        E2E_P2P=1 E2E_P2P_STRATEGY=$strat E2E_CALLS="$work/platform/calls.jsonl" "$build/e2e"
        rc=$?
        set -e
    done
fi
echo "== platform log: $work/platform.log"
grep -E "login:|enroll:|call |account|restart|NAT probe|hole punching" "$work/platform.log" | sed 's/^/   /' | tail -40
exit $rc

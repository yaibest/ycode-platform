#!/bin/bash
# The NAT lab's inside (run as root in the lab's Linux machine by e2e/natlab/run.sh; not by hand on a machine of
# yours: it makes network namespaces, a bridge and iptables rules).
#
#   lab.sh BIN_DIR OUT_DIR case...
#
# The network: the machine's own namespace is "the internet": a bridge br-nl with 203.0.113.1 (the platform: its
# signaling on 8443, the UDP relay and E1 on 3478, E2 on 3479) and 203.0.113.2 (E3: a second public IP, so the nodes
# tell EIM from ADM and EIF from ADF). E3 per case: "flag" the platform's TESTS ONLY --test-probe-e3 on
# 203.0.113.2:3480; "relay" a real relay server (`ycode-platform relay`) on 203.0.113.2 joined to the platform, its UDP
# relay port 3478 being E3 (it answers the probes with the day keys the platform sent it; no secrets there). Each case makes two homes: a router namespace (ra, rb) with a public
# address on the bridge (203.0.113.10, .20) doing NAT, and a home namespace behind it (ha 10.0.1.2, hb 10.0.2.2) with
# a libnpf node (natnode): the device in ha calls the host in hb. The routers' NAT, per case:
#   eim          Linux's MASQUERADE (endpoint-independent, the port kept, APDF: conntrack)
#   rnd          MASQUERADE --random-fully (a random port per destination: APDM, random, APDF)
#   sim:MAP:ALLOC:FILTER[:BLOCK[:OTHER]]   natsim (a userspace NAT on a TUN device; TCP still the kernel's MASQUERADE):
#                MAP eim/adm/apdm, ALLOC preserve/seq/block/random, FILTER eif/adf/apdf, BLOCK lo-hi (OTHER lo-hi:
#                the block toward everyone but the platform's two IPs)
# Per case one JSON line into OUT_DIR/results.jsonl: the profiles, the device's times, the platform's call record,
# the mappings each NAT made during the call. The platform is started again for each case (no state carried over).
set -u
BIN=$1 OUT=$2
shift 2
D=/tmp/natlab
CASES="$*"
mkdir -p "$D" "$OUT"
: > "$OUT/results.jsonl"

sysctl -qw net.ipv4.ip_forward=1
ip link del br-nl 2>/dev/null
ip link add br-nl type bridge && ip link set br-nl up
ip addr add 203.0.113.1/24 dev br-nl
ip addr add 203.0.113.2/24 dev br-nl
modprobe nf_conntrack 2>/dev/null || true

# the platform's data, made once
rm -rf "$D/platform"
"$BIN/ycode-platform" init --data "$D/platform" --name natlab --public 203.0.113.1 --port 8443 --udp-port 3478 >/dev/null
cfg=$("$BIN/ycode-platform" config --data "$D/platform")
field() { printf '%s' "$cfg" | python3 -c 'import json,sys; c=json.load(sys.stdin); v=c[sys.argv[1]]; print(v[0] if isinstance(v,list) else v)' "$1"; }
export E2E_ROOT=$(field roots) E2E_LIST=$(field serverlist) E2E_MODEL_CRED=$(field model_cred)

plat_start() {   # plat_start <brute_off 0|1> <E3: flag|relay>
    # (relay: a relay server's record with a join token, as the console's "add" makes it: the token's SHA-256 and the
    # key from its secret, relaynode.go newNodeToken)
    python3 - "$D/platform/state.json" "$1" "$2" "$D/relay.token" <<'PY'
import base64, hashlib, hmac, json, os, sys
p, brute, e3, tokf = sys.argv[1:]
s = json.load(open(p)) if os.path.exists(p) else {}
s.setdefault("settings", {})["brute_off"] = brute == "1"
s.setdefault("plans", {})["0"] = {"level": 0, "name": "natlab", "monthly_bytes": 0, "relay_kbps": 0, "max_hosts": 0}
s.pop("relay_nodes", None)
if e3 == "relay":
    b64 = lambda b: base64.urlsafe_b64encode(b).rstrip(b"=").decode()
    rid, secret = "rn" + os.urandom(6).hex(), b64(os.urandom(24))
    tok = rid + "." + secret
    key = hmac.new(secret.encode(), b"ycode-relay-node/1", hashlib.sha256).digest()
    s["relay_nodes"] = {rid: {"id": rid, "name": "natlab-e3", "hash": hashlib.sha256(tok.encode()).hexdigest(),
                              "key": b64(key), "created": 1}}
    open(tokf, "w").write(tok)
json.dump(s, open(p, "w"))
PY
    : > "$D/platform/calls.jsonl"
    local e3flag="--test-probe-e3 203.0.113.2:3480" from
    [ "$2" = relay ] && e3flag=""
    from=$(($(wc -l < "$OUT/platform.log" 2>/dev/null || echo 0) + 1))
    "$BIN/ycode-platform" serve --data "$D/platform" --listen 203.0.113.1:8443 --udp 203.0.113.1:3478 \
        --probe-udp 203.0.113.1:3479 $e3flag --dev-tls >> "$OUT/platform.log" 2>&1 &
    echo $! > "$D/plat.pid"
    rm -f "$D/relay.pid"
    for i in $(seq 1 100); do (exec 3<>/dev/tcp/203.0.113.1/8443) 2>/dev/null && break; sleep 0.1; done
    (exec 3<>/dev/tcp/203.0.113.1/8443) 2>/dev/null || { echo "the platform did not start"; return 1; }
    [ "$2" = relay ] || return 0
    YCP_JOIN=$(cat "$D/relay.token") "$BIN/ycode-platform" relay --control wss://203.0.113.1:8443/node --public 203.0.113.2 \
        --listen 203.0.113.2:8444 --port 8444 --udp 203.0.113.2:3478 --udp-port 3478 --dev-tls >> "$OUT/$CASE-relay.log" 2>&1 &
    echo $! > "$D/relay.pid"
    # E3 is there once the platform lists the relay server and the relay server has its day keys
    for i in $(seq 1 100); do
        tail -n +"$from" "$OUT/platform.log" | grep -q "NAT probe: E3 from 1 relay servers \[203.0.113.2:3478\]" \
            && grep -q "NAT probe keys for days" "$OUT/$CASE-relay.log" && { E3_SEEN=1; return 0; }
        sleep 0.1
    done
    echo "the relay server did not become E3"; return 0
}
plat_stop() {
    if [ -f "$D/relay.pid" ]; then
        kill "$(cat "$D/relay.pid")" 2>/dev/null
        while kill -0 "$(cat "$D/relay.pid")" 2>/dev/null; do sleep 0.1; done
        rm -f "$D/relay.pid"
    fi
    kill "$(cat "$D/plat.pid")" 2>/dev/null; while kill -0 "$(cat "$D/plat.pid")" 2>/dev/null; do sleep 0.1; done
}

# home <router ns> <home ns> <wan ip> <lan prefix> <mode>
home() {
    local R=$1 H=$2 WAN=$3 LAN=$4 MODE=$5
    ip netns add "$R"; ip netns add "$H"
    ip link add "$R-w" type veth peer name "$R-b"
    ip link set "$R-b" master br-nl up
    ip link set "$R-w" netns "$R"
    ip link add "$R-l" type veth peer name "$H-l"
    ip link set "$R-l" netns "$R"
    ip link set "$H-l" netns "$H"
    ip -n "$R" link set lo up
    ip -n "$R" addr add "$WAN/24" dev "$R-w"; ip -n "$R" link set "$R-w" up
    ip -n "$R" addr add "$LAN.1/24" dev "$R-l"; ip -n "$R" link set "$R-l" up
    ip -n "$H" link set lo up
    ip -n "$H" addr add "$LAN.2/24" dev "$H-l"; ip -n "$H" link set "$H-l" up
    ip -n "$H" route add default via "$LAN.1"
    ip netns exec "$R" sysctl -qw net.ipv4.ip_forward=1 net.ipv4.conf.all.rp_filter=0 net.ipv4.conf.default.rp_filter=0
    case $MODE in
    eim | rnd)
        ip netns exec "$R" iptables -t nat -A POSTROUTING -o "$R-w" -j MASQUERADE $([ "$MODE" = rnd ] && echo --random-fully)
        # an unsolicited datagram from outside (no mapping: the filter drops it) is dropped before conntrack confirms
        # its entry: confirmed, the entry would hold the tuple, and the inside host's own datagram to that peer
        # later would get another port (Linux avoids the clash), breaking the mapping the peer was told of
        ip netns exec "$R" iptables -A INPUT -i "$R-w" -p udp -m conntrack --ctstate NEW -j DROP
        ;;
    sim:*)
        IFS=: read -r _ map alloc filter block other <<<"$MODE"
        ip netns exec "$R" iptables -t nat -A POSTROUTING -o "$R-w" -p tcp -j MASQUERADE
        ip netns exec "$R" "$BIN/natsim" -tun nat0 -wan "$WAN" -map "$map" -alloc "$alloc" -filter "$filter" \
            ${block:+-block $block} ${other:+-block-other $other} -stats "$D/$R.stats" > "$OUT/$CASE-$R-natsim.log" 2>&1 &
        echo $! > "$D/$R.natsim"
        for i in $(seq 1 50); do ip -n "$R" link show nat0 >/dev/null 2>&1 && break; sleep 0.1; done
        ip -n "$R" link set nat0 up
        ip netns exec "$R" sysctl -qw net.ipv4.conf.nat0.rp_filter=0
        ip -n "$R" rule add iif "$R-l" ipproto udp lookup 100
        ip -n "$R" route add default dev nat0 table 100
        ;;
    esac
}
unhome() {
    local R=$1 H=$2
    [ -f "$D/$R.natsim" ] && kill "$(cat "$D/$R.natsim")" 2>/dev/null && rm -f "$D/$R.natsim" "$D/$R.stats"
    ip netns del "$H" 2>/dev/null; ip netns del "$R" 2>/dev/null
    ip link del "$R-b" 2>/dev/null
}
# the NAT's mappings (external ports): natsim's made since its reset; Linux's: the external ports of the router's
# conntrack entries of the inside's UDP flows (their reply's destination port), listed into a file
ports() { ip netns exec "$1" conntrack -L -p udp 2>/dev/null | awk '{s=""; d=""; n=0; for (i=1;i<=NF;i++) { if ($i ~ /^src=/) { n++; if (n==1) s=substr($i,5) } if ($i ~ /^dport=/) d=substr($i,7) } if (s ~ /^10\./) print d}' | sort -u; }
mappings() {   # mappings <router> [the baseline's file]: made since the call
    if [ -f "$D/$1.stats" ]; then python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["created"])' "$D/$1.stats" 2>/dev/null || echo 0
    else ports "$1" | comm -23 - "${2:-/dev/null}" | wc -l; fi
}
reset_mappings() { [ -f "$D/$1.natsim" ] && kill -USR1 "$(cat "$D/$1.natsim")"; ports "$1" > "$D/$1.base"; }

serial=0
run_case() {   # run_case <name> <mode A> <mode B> <brute_off> <wait ms> <E3>
    CASE=$1
    local A=$2 B=$3 BRUTE=$4 WAIT=$5 E3=$6 C="$D/case-$1"
    rm -rf "$C"; mkdir -p "$C"
    serial=$((serial + 1))
    E3_SEEN=0
    plat_start "$BRUTE" "$E3" || return 1
    home ra ha 203.0.113.10 10.0.1 "$A"
    home rb hb 203.0.113.20 10.0.2 "$B"
    E2E_SERIAL="natlab-$serial-$$" ip netns exec hb "$BIN/natnode" host "$C/host" > "$OUT/$CASE-host.log" 2>&1 &
    local hp=$!
    for i in $(seq 1 400); do [ -f "$C/host/number" ] && break; sleep 0.1; done
    if [ ! -f "$C/host/number" ]; then
        echo "{\"case\":\"$CASE\",\"error\":\"the host did not come online\"}" >> "$OUT/results.jsonl"
        kill $hp; unhome ra ha; unhome rb hb; plat_stop; return 1
    fi
    E2E_WAIT_MS=$WAIT ip netns exec ha "$BIN/natnode" device "$C/dev" "$(cat "$C/host/number")" > "$C/dev.out" 2> "$OUT/$CASE-device.log" &
    local dp=$!
    for i in $(seq 1 600); do grep -q CALLING "$C/dev.out" 2>/dev/null && break; sleep 0.1; done
    reset_mappings ra; reset_mappings rb
    local ma=0 mb=0 x
    while kill -0 $dp 2>/dev/null; do   # the most each NAT had made since the call
        x=$(mappings ra "$D/ra.base"); [ "$x" -gt $ma ] && ma=$x
        x=$(mappings rb "$D/rb.base"); [ "$x" -gt $mb ] && mb=$x
        sleep 0.5
    done
    touch "$C/host/stop"
    for i in $(seq 1 50); do kill -0 $hp 2>/dev/null || break; sleep 0.1; done
    kill $hp 2>/dev/null
    sleep 0.5
    python3 - "$CASE" "$A" "$B" "$BRUTE" "$C" "$D/platform/calls.jsonl" "$ma" "$mb" "$E3" "$E3_SEEN" >> "$OUT/results.jsonl" <<'PY'
import json, sys
case, a, b, brute, c, calls, ma, mb, e3, e3seen = sys.argv[1:]
res = {}
for l in open(c + "/dev.out"):
    if l.startswith("RESULT "):
        res = json.loads(l[7:])
num = open(c + "/host/number").read().strip()
rec = {}
for l in open(calls):
    try:
        r = json.loads(l)
    except ValueError:
        continue
    if r.get("callee") == num and r.get("accepted"):
        rec = r
print(json.dumps({"case": case, "a": a, "b": b, "brute_off": brute == "1", "nat_a": res.get("nat", ""),
                  "nat_b": open(c + "/host/nat").read().strip(), "device": res, "record": rec,
                  "mappings": [int(ma), int(mb)], "e3": e3, "e3_seen": e3seen == "1"}))
PY
    unhome ra ha; unhome rb hb
    plat_stop
}

for spec in $CASES; do
    IFS='|' read -r name a b brute wait e3 <<<"$spec"
    echo "== case $name: $a | $b$([ "${brute:-0}" = 1 ] && echo " (brute force off)")$([ "${e3:-flag}" = relay ] && echo " (E3: a relay server)")"
    run_case "$name" "$a" "$b" "${brute:-0}" "${wait:-30000}" "${e3:-flag}"
done
ip link del br-nl 2>/dev/null
exit 0

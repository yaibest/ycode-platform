#!/bin/bash
# The NAT lab (ycode plan 16 step 4's gate): hole punching between two libnpf nodes, each behind a NAT of its own, in
# network namespaces of one Linux machine, against this platform. macOS with OrbStack (`orb`): the machine is made
# for the run (ycode-e2e-natlab) and deleted after it whatever happens; no other machine is touched.
#
#   e2e/natlab/run.sh [case...]           the cases (all by default; names below)
#   NATLAB_KEEP=1 e2e/natlab/run.sh       keep the machine (then `orb delete -f ycode-e2e-natlab`)
#
# LIBNPF_SRC: libnpf's sources (default ycode's vendored copy, as e2e/run.sh), built in the machine; the platform and
# natsim (e2e/natlab/natsim) are built here for linux/arm64. What each case runs is in lab.sh; the checks here: the
# strategy 7.1 gives (nat-traversal.md), punched or not, and section 8's limits (the sockets and probes in the
# platform's call record, the mappings the NATs made). Results: e2e/build/natlab/results.jsonl and a table.
set -u
here=$(cd "$(dirname "$0")" && pwd)
top=$(cd "$here/../.." && pwd)
W=$top/e2e/build/natlab
VM=ycode-e2e-natlab
LIBNPF_SRC=${LIBNPF_SRC:-/Volumes/WorkSpace/Projects/Idea/ycode/third_party/libnpf}
MONOCYPHER_SRC=${MONOCYPHER_SRC:-$(dirname "$LIBNPF_SRC")/monocypher}

# name|router A (the caller's)|router B (the callee's)|brute force off|wait for a direct path (ms)|E3
# E3: "flag" the platform's --test-probe-e3 on 203.0.113.2:3480 (TESTS ONLY), "relay" a real relay server joined to
# the platform on 203.0.113.2 (its UDP relay port 3478 is E3: ycode plan 16 step 2, PN2)
ALL="s1-cone|eim|eim|0|20000
s3-random|eim|rnd|0|30000
relay-random|rnd|rnd|0|8000
s1-filter|sim:eim:preserve:eif|rnd|0|20000
s2-seq|sim:apdm:seq:apdf|eim|0|30000
s2b-seq|sim:apdm:seq:apdf|sim:apdm:seq:apdf|0|30000
s3-block|eim|sim:apdm:block:apdf:20000-20511|0|30000
s4-adf|rnd|sim:apdm:random:adf|0|30000
s4-block|sim:apdm:block:apdf:20000-20511|sim:apdm:block:adf:30000-30511|0|30000
s3-block-miss|eim|sim:apdm:block:apdf:20000-20511:40000-40511|0|45000
relay-block|sim:apdm:block:apdf:20000-20511|rnd|0|8000
brute-off|eim|rnd|1|8000
s1-cone-e3relay|eim|eim|0|20000|relay
s3-random-e3relay|eim|rnd|0|30000|relay
s1-filter-e3relay|sim:eim:preserve:eif|rnd|0|20000|relay
s3-adm-e3relay|sim:adm:preserve:apdf|eim|0|30000|relay"
# what 7.1 gives each (the round that runs after the first, when the first is the host4 one: none here), and whether
# it punches: strategy|punched
expect() {
    case $1 in
    s1-cone) echo "S1|1" ;; s3-random) echo "S3|1" ;; relay-random) echo "skip:no_strategy|0" ;;
    s1-filter) echo "S1|1" ;; s2-seq) echo "S2|1" ;; s2b-seq) echo "S2B|1" ;; s3-block) echo "S3|1" ;;
    s4-adf) echo "S4|1" ;; s4-block) echo "S4|1" ;; relay-block) echo "skip:no_strategy|0" ;; s3-block-miss) echo "S3|1" ;;
    brute-off) echo "skip:no_strategy|0" ;;
    s1-cone-e3relay) echo "S1|1" ;; s3-random-e3relay) echo "S3|1" ;; s1-filter-e3relay) echo "S1|1" ;;
    s3-adm-e3relay) echo "S3|1" ;;
    esac
}
# what the nodes must measure with E3 from a relay server (the caller's|the callee's: words of their nat line); none
# for the others (their E3 is the test flag's)
expect_nat() {
    case $1 in
    s1-cone-e3relay) echo "map=EIM|map=EIM" ;; s3-random-e3relay) echo "map=EIM|map=APDM" ;;
    s1-filter-e3relay) echo "map=EIM,filter=EIF|map=APDM" ;; s3-adm-e3relay) echo "map=ADM|map=EIM" ;;
    *) echo "|" ;;
    esac
}

command -v orb >/dev/null || { echo "skip  natlab: OrbStack (orb) not installed"; exit 0; }
cases=""
if [ $# -gt 0 ]; then
    for n in "$@"; do
        l=$(printf '%s\n' "$ALL" | grep "^$n|") || { echo "natlab: no case $n"; exit 2; }
        cases="$cases $l"
    done
else
    cases=$(printf '%s\n' "$ALL" | tr '\n' ' ')
fi

cleanup() {
    [ "${NATLAB_KEEP:-0}" = 1 ] && { echo "kept: $VM"; return; }
    case $VM in ycode-e2e-*) orb delete -f "$VM" >/dev/null 2>&1 ;; esac
}
trap cleanup EXIT
on() { orb -m "$VM" -u root "$@"; }

rm -rf "$W/bin" "$W/out" && mkdir -p "$W/bin" "$W/out"
echo "--- building (linux/arm64)"
(cd "$top" && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o "$W/bin/ycode-platform" ./cmd/ycode-platform \
    && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o "$W/bin/natsim" ./e2e/natlab/natsim) || { echo "FAIL  natlab: the Go build"; exit 1; }

echo "--- the machine $VM"
if [ "${NATLAB_REUSE:-0}" != 1 ] || ! orb list -q | grep -qx "$VM"; then
    cleanup
    for try in 1 2 3; do orb create ubuntu:noble "$VM" >/dev/null 2>&1; orb list -q | grep -qx "$VM" && break; sleep 5; done
    orb list -q | grep -qx "$VM" || { echo "FAIL  natlab: machine $VM not made"; exit 1; }
fi
on sh -c "export DEBIAN_FRONTEND=noninteractive; apt-get update -qq >/dev/null && apt-get install -y -qq build-essential cmake iproute2 iptables conntrack python3 >/dev/null 2>&1" \
    || { echo "FAIL  natlab: packages"; exit 1; }
for i in $(seq 1 10); do on test -x "$W/bin/natsim" && break; sleep 1; done   # (a new machine's view of this Mac's folders can lag)

echo "--- libnpf and natnode in the machine"
B=/tmp/nlbuild
on sh -c "rm -rf $B && mkdir -p $B && cmake -S '$top/e2e/libnpf' -B $B/libnpf -DCMAKE_BUILD_TYPE=RelWithDebInfo -DLIBNPF_SRC='$LIBNPF_SRC' \
    -DMONOCYPHER_SRC='$MONOCYPHER_SRC' > $B/cmake.log 2>&1 && cmake --build $B/libnpf -j8 --target npf_common npf_mbedtls monocypher anliu > $B/build.log 2>&1" \
    || { echo "FAIL  natlab: libnpf"; on tail -20 $B/build.log; on tail -20 $B/cmake.log; exit 1; }
lib() { on sh -c "find $B/libnpf -name 'lib$1.a' | head -1"; }
on sh -c "cc -std=c99 -Wall -Wextra -O1 -I'$LIBNPF_SRC/include' '$here/natnode.c' $(lib npf_common) $(lib anliu) $(lib npf_mbedtls) $(lib monocypher) -lpthread -lm -o $B/natnode" \
    || { echo "FAIL  natlab: natnode"; exit 1; }
on cp $B/natnode "$W/bin/natnode"

echo "--- the cases"
on bash "$here/lab.sh" "$W/bin" "$W/out" $cases | sed 's/^/   /'

# the checks and the table
fail=0
python3 - "$W/out/results.jsonl" "$(for c in $cases; do n=${c%%|*}; echo "$n=$(expect "$n")"; done | tr '\n' ' ')" \
    "$(for c in $cases; do n=${c%%|*}; echo "$n=$(expect_nat "$n")"; done | tr '\n' ' ')" <<'PY' || fail=1
import json, sys
want = dict(x.split("=", 1) for x in sys.argv[2].split())
want_nat = dict(x.split("=", 1) for x in sys.argv[3].split())
rows, bad = [], 0
def ok(cond, what):
    global bad
    if not cond:
        bad += 1
        print("FAIL  natlab: " + what)
    return cond
for l in open(sys.argv[1]):
    r = json.loads(l)
    case = r["case"]
    ws, wp = want[case].split("|")
    if "error" in r:
        ok(False, f"{case}: {r['error']}")
        continue
    rec, dev = r["record"], r["device"]
    for side, words in zip(("a", "b"), want_nat.get(case, "|").split("|")):
        line = r.get("nat_" + side, "")
        for w in filter(None, words.split(",")):
            ok(w in line.split(), f"{case}: {side} measured {line!r}, wanted {w} (E3 from the relay server)")
    if r.get("e3") == "relay":
        ok(r.get("e3_seen"), f"{case}: the platform did not list the relay server as E3")
    rounds = rec.get("rounds", [])
    strats = [x["s"] for x in rounds]
    first = strats[0] if strats else "none"
    punched = dev.get("direct_ms", -1) >= 0
    win = next((x for x in rounds if x.get("r") == "ok"), None)
    ok(first.split("+")[0] == ws, f"{case}: strategy {first}, 7.1 gives {ws} ({r['nat_a']} | {r['nat_b']})")
    ok(punched == (wp == "1"), f"{case}: {'direct' if punched else 'relay'} (wanted {'direct' if wp == '1' else 'relay'}): {dev.get('log', '')[:300]}")
    ok(dev.get("up_ms", -1) >= 0, f"{case}: the session came up (relay or direct)")
    if wp == "0":
        ok(not rec.get("p2p"), f"{case}: the record has no direct path")
    # section 8: sockets <= 256, the spray <= 2000 at <= 200/s (the record's numbers); what the sides sent, and the
    # mappings the NATs made during the call, within them (a few for the relay, the probe, the main socket)
    for x in rounds:
        sock, m, sent = x.get("sock", 0), x.get("m", 0), x.get("sent", [-1, -1])
        ok(sock <= 256 and m <= 2000, f"{case} round {x['n']}: {sock} sockets, {m} probes")
        if x.get("hard"):
            e = 1 if x["hard"] == "a" else 0
            ok(sent[e] <= m + 300, f"{case} round {x['n']}: the sprayer sent {sent[e]} (m {m})")
    if case == "s3-block-miss":   # 7.3: the measured block sprayed first, it misses; then every port, at once
        ok(len(rounds) >= 2 and rounds[0].get("range") and rounds[0]["r"] in ("fail", "timeout") and
           rounds[1]["s"].startswith("S3") and not rounds[1].get("range"),
           f"{case}: the guessed range first, then every port: {rounds}")
    ma, mb = r["mappings"]
    lim = [40, 40]
    s = first.split("+")[0]
    for x in rounds:
        if x.get("hard"):
            h = 0 if x["hard"] == "a" else 1
            lim[h] = max(lim[h], x.get("sock", 0) + 40)
            if s == "S4":
                lim[1 - h] = max(lim[1 - h], x.get("m", 0) + 40)   # the sprayer is hard too: a mapping a probe
            else:
                lim[1 - h] = max(lim[1 - h], 40)
    if s == "S2B":
        lim = [133 + 40, 133 + 40]
    if s == "S3" or s == "S2" or s == "S4" or s == "S2B":
        nr = max(1, len([x for x in rounds if x["s"].startswith(s)]))
        lim = [l * nr for l in lim]
    ok(ma <= lim[0] and mb <= lim[1], f"{case}: the NATs' mappings {ma} / {mb} within {lim[0]} / {lim[1]}")
    rows.append((case + (" (E3 relay)" if r.get("e3") == "relay" else ""), r["a"], r["b"], " ".join(strats) or "-", "direct" if punched else "relay",
                 f"{dev.get('direct_ms')} ms" if punched else "-", win.get("ms", "-") if win else "-",
                 f"{win.get('sock', 0) if win else max([x.get('sock', 0) for x in rounds] or [0])}",
                 f"{win.get('m', 0) if win else max([x.get('m', 0) for x in rounds] or [0])}",
                 "/".join(str(v) for v in (win or (rounds[-1] if rounds else {})).get("sent", [])), f"{ma}/{mb}"))
print()
hdr = ("case", "NAT A (caller)", "NAT B (callee)", "rounds", "result", "to direct", "round ms", "sockets", "spray m",
       "sent a/b", "mappings a/b")
w = [max(len(str(x[i])) for x in rows + [hdr]) for i in range(len(hdr))]
for x in [hdr] + rows:
    print("  ".join(str(v).ljust(w[i]) for i, v in enumerate(x)))
print()
for l in open(sys.argv[1]):
    r = json.loads(l)
    print(f"{r['case']}: A {r.get('nat_a', '')}")
    print(f"{' ' * len(r['case'])}  B {r.get('nat_b', '')}")
print(f"\n{'PASS' if not bad else 'FAIL'}: {len(rows)} cases, {bad} checks failed")
sys.exit(1 if bad else 0)
PY
exit $fail

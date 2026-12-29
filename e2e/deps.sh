# The sources e2e/run.sh and e2e/natlab/run.sh build against: LIBNPF_SRC and MONOCYPHER_SRC. Sourced by them, with
# $top set (this repository). What is not given is fetched at the commit fixed here into e2e/build/src, once a commit
# (git and the network the first time only).
#
# LIBNPF_COMMIT is the libnpf the clients run (ycode's and yremote's submodule third_party/libnpf): when they take
# another, change it here too.
LIBNPF_URL=https://github.com/yaibest/libnpf.git
LIBNPF_COMMIT=2d6ec591a0b56cac1af858345904452454b19799          # branch yaibest: 0.9.28 with ycode's patches
MONOCYPHER_URL=https://github.com/yaibest/ycode.git
MONOCYPHER_COMMIT=00f6ad187005ece8c7de235c50da3e37d9f11c0f      # third_party/monocypher: 4.0.3
MONOCYPHER_PATH=third_party/monocypher

# fetch_src DIR URL COMMIT PATH: PATH (. all) of that commit alone, no history, into DIR. DIR is made
# last, by a rename: it is there whole or not at all
fetch_src() {
    [ -d "$1" ] && return 0
    echo "== fetching $2 $3 ($4)"
    mkdir -p "$(dirname "$1")"
    _filter=
    [ "$4" = . ] || _filter=--filter=blob:none      # (the files checked out are then asked for apart)
    _tmp=$(mktemp -d "$1.XXXXXX") || return 1
    if git init -q "$_tmp" && git -C "$_tmp" remote add origin "$2" \
        && git -C "$_tmp" config gc.auto 0 \
        && git -C "$_tmp" config http.lowSpeedLimit 1000 && git -C "$_tmp" config http.lowSpeedTime 30 \
        && git -C "$_tmp" fetch -q --depth 1 $_filter origin "$3" \
        && git -C "$_tmp" checkout -q FETCH_HEAD -- "$4"; then
        rm -rf "$_tmp/.git"
        mv "$_tmp" "$1" && return 0
    fi
    rm -rf "$_tmp"
    echo "e2e: could not fetch $2 at $3 (offline? give LIBNPF_SRC and MONOCYPHER_SRC)" >&2
    return 1
}

_src=$top/e2e/build/src
# given ones may be relative to where the script was started: CMake would take them from elsewhere
if [ -n "${LIBNPF_SRC:-}" ]; then LIBNPF_SRC=$(cd "$LIBNPF_SRC" && pwd) || exit 1; fi
if [ -n "${MONOCYPHER_SRC:-}" ]; then MONOCYPHER_SRC=$(cd "$MONOCYPHER_SRC" && pwd) || exit 1; fi
# beside a given libnpf, its client's Monocypher (ycode/third_party/{libnpf,monocypher}), when there is one
if [ -z "${MONOCYPHER_SRC:-}" ] && [ -n "${LIBNPF_SRC:-}" ] && [ -f "$(dirname "$LIBNPF_SRC")/monocypher/monocypher.c" ]; then
    MONOCYPHER_SRC=$(dirname "$LIBNPF_SRC")/monocypher
fi
if [ -z "${LIBNPF_SRC:-}" ]; then
    LIBNPF_SRC=$_src/libnpf-$LIBNPF_COMMIT
    fetch_src "$LIBNPF_SRC" "$LIBNPF_URL" "$LIBNPF_COMMIT" . || exit 1
fi
if [ -z "${MONOCYPHER_SRC:-}" ]; then
    MONOCYPHER_SRC=$_src/monocypher-$MONOCYPHER_COMMIT/$MONOCYPHER_PATH
    fetch_src "$_src/monocypher-$MONOCYPHER_COMMIT" "$MONOCYPHER_URL" "$MONOCYPHER_COMMIT" "$MONOCYPHER_PATH" || exit 1
fi

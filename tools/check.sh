#!/bin/bash
# The quick check, what CI's go and web jobs look at (.github/workflows/ci.yml): gofmt, vet, the tests, the Linux
# builds, the scripts parsed, the web pages linted and built again, and web/dist (what go build embeds) being that
# build. The steps run side by side: 40 s. Nothing is written in the checkout but tsc's cache in web/node_modules.
# Not here: the real libnpf against the platform (e2e/run.sh), the container images. Every step that fails is shown;
# exit 1 when one did.
set -u
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1
[ -d web/node_modules ] || tools/worktree-setup.sh || exit 1

LOGS=$(mktemp -d) || exit 1
trap 'rm -rf "$LOGS"' EXIT
STEPS=() FAILED=0
start() { local i=${#STEPS[@]} s; STEPS+=("$1"); shift; ( s=$SECONDS; "$@" >"$LOGS/$i.out" 2>&1; echo "$? $((SECONDS - s))" >"$LOGS/$i.end" ) & }
finish() {   # what was started, in that order
    local i code secs
    wait
    for i in "${!STEPS[@]}"; do
        code=1 secs=0; [ -f "$LOGS/$i.end" ] && read -r code secs <"$LOGS/$i.end"
        if [ "$code" = 0 ]; then echo "ok    ${STEPS[$i]} ($secs s)"; else echo "FAIL  ${STEPS[$i]}"; tail -30 "$LOGS/$i.out"; FAILED=1; fi
    done
}
formatted() { local bad; bad=$(gofmt -l cmd internal deploy web/embed.go) && [ -z "$bad" ] || { echo "not gofmt'ed: $bad"; return 1; }; }
linux() { local a; for a in amd64 arm64; do GOOS=linux GOARCH=$a CGO_ENABLED=0 go build -trimpath -o "$LOGS/platform-$a" ./cmd/ycode-platform || return 1; done; }
scripts() { local f bad=0; for f in $(git ls-files '*.sh'); do sh -n "$f" 2>/dev/null || bash -n "$f" || bad=1; done; return $bad; }
pages() {
    (cd web && pnpm exec tsc -b && pnpm exec vite build --outDir "$LOGS/dist" --emptyOutDir) || return 1
    diff -rq web/dist "$LOGS/dist" || { echo "web/dist is not web/src's build: run pnpm build in web/ and commit dist"; return 1; }
}
start "gofmt" formatted
start "vet" go vet ./...
start "tests" go test ./... -count=1
start "Linux builds" linux
start "scripts parse" scripts
start "web: lint" pnpm --dir web lint
start "web: dist is its build" pages
finish
exit $FAILED

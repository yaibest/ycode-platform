#!/bin/sh
# A new git worktree made ready to check: the web pages' packages (web/node_modules), from pnpm's store when it has
# them. ycode runs it once in each new worktree (.ycode/run.json); by hand, any number of times.
set -eu
cd "$(dirname "$0")/../web"
pnpm install --frozen-lockfile --prefer-offline

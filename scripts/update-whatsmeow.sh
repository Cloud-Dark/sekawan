#!/usr/bin/env sh
# Update whatsmeow and rebuild sekawan.
#
#   scripts/update-whatsmeow.sh          # latest upstream (go.mau.fi/whatsmeow)
#   scripts/update-whatsmeow.sh --fork   # use the backup fork instead of upstream
#
# Upstream is tried first; if it cannot be fetched, the backup fork is cloned
# into third_party/whatsmeow and wired in with a go.mod replace directive.
# If the new version does not build, go.mod/go.sum are restored.
set -u
cd "$(dirname "$0")/.."
FORK_URL="${SEKAWAN_WHATSMEOW_FORK:-https://github.com/Cloud-Dark/whatsmeow}"
BIN=bin/sekawan
[ -x "$BIN" ] && "$BIN" stop >/dev/null 2>&1

cp go.mod go.mod.bak && cp go.sum go.sum.bak

use_fork() {
  echo "Using backup fork: $FORK_URL"
  if [ -d third_party/whatsmeow/.git ]; then
    git -C third_party/whatsmeow pull --ff-only || return 1
  else
    mkdir -p third_party && git clone --depth 1 "$FORK_URL" third_party/whatsmeow || return 1
  fi
  go mod edit -replace go.mau.fi/whatsmeow=./third_party/whatsmeow && go mod tidy
}

use_upstream() {
  echo "Fetching latest upstream whatsmeow"
  go mod edit -dropreplace go.mau.fi/whatsmeow
  go get go.mau.fi/whatsmeow@latest && go mod tidy
}

if [ "${1:-}" = "--fork" ]; then
  use_fork || { echo "Fork update failed." >&2; mv go.mod.bak go.mod; mv go.sum.bak go.sum; exit 1; }
else
  use_upstream || use_fork || { echo "Both upstream and fork failed." >&2; mv go.mod.bak go.mod; mv go.sum.bak go.sum; exit 1; }
fi

mkdir -p bin
if CGO_ENABLED=0 go build -trimpath -o "$BIN" ./cmd/sekawan && go test ./...; then
  rm -f go.mod.bak go.sum.bak
  "$BIN" version
  echo "Update OK. Start again with: $BIN start"
else
  echo "New whatsmeow does not build against sekawan. Restoring previous go.mod/go.sum." >&2
  echo "See AGENTS.md > 'When whatsmeow changes its API' to adapt cmd/sekawan." >&2
  mv go.mod.bak go.mod; mv go.sum.bak go.sum
  CGO_ENABLED=0 go build -trimpath -o "$BIN" ./cmd/sekawan
  exit 2
fi

#!/usr/bin/env bash
# Self-test of scripts/check-no-fake-provider.sh: proves its marker grep is
# not vacuous (it finds the marker in a test binary that includes the fake)
# and that the guard passes on the real tree.
set -euo pipefail
cd "$(dirname "$0")/.."

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

CHECK_NO_FAKE_SOURCED=1 source scripts/check-no-fake-provider.sh

go test -c -tags tsefake -o "$tmp/fake.test" ./src/internal/tseprovider/tsefake
n=$(count_marker "$tmp/fake.test")
if [ "$n" -lt 1 ]; then
  echo "FAIL: marker grep found nothing in a binary that contains the fake" >&2
  exit 1
fi
echo "ok: marker grep finds the fake ($n hit)"

# Fail path 1: a planted wasm carrying the marker must be refused.
mkdir -p "$tmp/badwasm/bin"
printf 'xx%s-planted\n' "$MARKER" >"$tmp/badwasm/bin/plugin.wasm"
if (cd "$tmp/badwasm" && check_wasm 2>/dev/null); then
  echo "FAIL: check_wasm accepted a wasm that carries the marker" >&2
  exit 1
fi
echo "ok: check_wasm refuses a planted marker"

# Fail path 2: a copy of the module whose package main imports the contract
# suite must be refused by the import-graph check.
mkdir -p "$tmp/badmod"
cp go.mod go.sum "$tmp/badmod/"
cp -R src "$tmp/badmod/src"
# The copy without the planted file must pass first, so the refusal below is
# caused by the import and not by a broken copy.
(cd "$tmp/badmod" && check_deps >/dev/null)
cat >"$tmp/badmod/src/zz_planted_import.go" <<'EOF'
//go:build wasip1

package main

import _ "github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/providertest"
EOF
if out=$(cd "$tmp/badmod" && check_deps 2>&1); then
  echo "FAIL: check_deps accepted a planted providertest import" >&2
  exit 1
fi
if ! grep -q "in the wasm import graph" <<<"$out"; then
  echo "FAIL: check_deps refused for another reason: $out" >&2
  exit 1
fi
echo "ok: check_deps refuses a planted import"

bash scripts/check-no-fake-provider.sh
echo "ok: guard passes on the real tree"

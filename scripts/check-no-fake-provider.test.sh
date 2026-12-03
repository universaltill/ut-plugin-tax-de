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

# The ftstub marker grep is not vacuous either: the adapter's test binary
# links ftstub, so it must carry the stub marker.
go test -c -o "$tmp/ft.test" ./src/internal/tseprovider/fiskaltrust
if [ "$(grep -c -a -- "$FT_MARKER" "$tmp/ft.test" || true)" -lt 1 ]; then
  echo "FAIL: ftstub marker grep found nothing in a binary that contains the stub" >&2
  exit 1
fi
echo "ok: ftstub marker grep finds the stub"

# Fail path 0: a planted wasm carrying the ftstub marker must be refused.
mkdir -p "$tmp/badft/bin"
printf 'xx%s-planted\n' "$FT_MARKER" >"$tmp/badft/bin/plugin.wasm"
if (cd "$tmp/badft" && check_wasm 2>/dev/null); then
  echo "FAIL: check_wasm accepted a wasm that carries the ftstub marker" >&2
  exit 1
fi
echo "ok: check_wasm refuses a planted ftstub marker"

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

# Fail path 3: the same refusal for a planted ftstub import.
cat >"$tmp/badmod/src/zz_planted_import.go" <<'EOF2'
//go:build wasip1

package main

import _ "github.com/universaltill/ut-plugin-tax-de/src/internal/tseprovider/fiskaltrust/ftstub"
EOF2
if out=$(cd "$tmp/badmod" && check_deps 2>&1); then
  echo "FAIL: check_deps accepted a planted ftstub import" >&2
  exit 1
fi
if ! grep -q "in the wasm import graph" <<<"$out"; then
  echo "FAIL: check_deps refused the ftstub import for another reason: $out" >&2
  exit 1
fi
echo "ok: check_deps refuses a planted ftstub import"

bash scripts/check-no-fake-provider.sh
echo "ok: guard passes on the real tree"

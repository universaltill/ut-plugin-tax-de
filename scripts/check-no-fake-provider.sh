#!/usr/bin/env bash
# Release guard (ut-docs#7294): the test-only fake TSE provider and its
# contract suite, and the test-only fiskaltrust stub server (ftstub,
# ut-docs#7296), must never be in the shipped wasm. Two checks, fail closed:
#  1. the wasm import graph of ./src lists none of tsefake, providertest,
#     fiskaltrust/ftstub;
#  2. the built bin/plugin.wasm contains neither signature marker.
set -euo pipefail

MARKER="UT-TSE-FAKE-PROVIDER-NO-REAL-SIGNATURE"
FT_MARKER="UT-FT-STUB-NO-REAL-SIGNATURE"

# count_marker FILE: prints how many lines of FILE contain the marker.
count_marker() {
  grep -c -a -- "$MARKER" "$1" || true
}

check_deps() {
  local deps
  if ! deps=$(GOOS=wasip1 GOARCH=wasm go list -deps ./src); then
    echo "FAIL: go list -deps ./src failed" >&2
    return 1
  fi
  if grep -E '/tseprovider/(tsefake|providertest|fiskaltrust/ftstub)' <<<"$deps"; then
    echo "FAIL: test-only provider package is in the wasm import graph" >&2
    return 1
  fi
}

check_wasm() {
  local n m
  n=$(count_marker bin/plugin.wasm)
  if [ "$n" != "0" ]; then
    echo "FAIL: fake provider marker found in bin/plugin.wasm" >&2
    return 1
  fi
  m=$(grep -c -a -- "$FT_MARKER" bin/plugin.wasm || true)
  if [ "$m" != "0" ]; then
    echo "FAIL: fiskaltrust stub marker found in bin/plugin.wasm" >&2
    return 1
  fi
}

main() {
  cd "$(dirname "$0")/.."
  check_deps
  bash scripts/build.sh
  check_wasm
  echo "ok: no fake provider in the release wasm"
}

# Sourced by the self-test with CHECK_NO_FAKE_SOURCED=1: only the functions.
if [ -z "${CHECK_NO_FAKE_SOURCED:-}" ]; then
  main "$@"
fi

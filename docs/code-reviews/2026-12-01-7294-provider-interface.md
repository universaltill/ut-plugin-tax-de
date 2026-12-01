# Review: TSE provider interface, contract suite and test-only fake (ut-docs#7294, plugin half)

- **Change**: new `src/internal/tseprovider/` (types: 9 ops, 5 answer kinds,
  capabilities), `providertest/` (contract suite), `tsefake/` (build tag
  `tsefake`, test-only); release guard `scripts/check-no-fake-provider.sh`
  + `.test.sh`; CI steps; README/CLAUDE.md sections; version 0.14.0 -> 0.14.1.
  `src/main.go` untouched: today's fiskaly client is not behind the interface
  (ADR-0226 amendment 2026-11-29 item 3).
- **Author**: Dev agent (Sonnet). **Reviewer**: Opus 5.5, one combined
  Reviewer for the epic-fiscal-devices batch (Fable unavailable until
  2026-12-02; the different-model rule is met by Opus vs the Sonnet author).
- **Pre-flight**: manifest version bumped (0.14.1) -> updated; README ->
  updated; CLAUDE.md -> updated; help/website -> n/a (internal, nothing
  user-visible, no selector); ADR -> n/a (implements ADR-0226 Decision 3,
  no amendment needed); taxonomy/host functions -> n/a.

## Checked

- ADR-0226 Decision 3: 9 ops in table order, 5 kinds, `SignStatus` maps
  not_supported and invalid kinds to `unreachable` (sign nothing); network,
  auth and device faults are `unreachable`, never `cannot-sign` (ADR-0136),
  pinned by `TestFake_NetworkAuthDeviceFaultsAreUnreachableNeverCannotSign`.
- ADR-0227 (Proposed) not pre-empted: the package is under `src/internal`,
  documented as "not shaped for extraction".
- ADR-0040: no certified/compliant/TSE-ready wording added. The manifest name
  "Germany Fiscal Compliance (TSE + DSFinV-K)" is pre-existing (not this change).
- Security: no credential field in the fake (pinned), no network, no host
  function; fake not selectable (no selector exists); the guard fails closed
  (a `go list` error fails the build).
- Money: the provider passes the fiscalsign decimal strings through, never
  recomputes amounts.

## Findings

| # | Severity | Finding | Outcome |
|---|---|---|---|
| R1 | Low (hardening, Tester's idea) | `check-no-fake-provider.test.sh` only proved the marker grep finds the marker; it never proved `check_wasm` / `check_deps` refuse a bad input, so a guard edited to always pass would still pass its self-test. | **Fixed**: the self-test now (a) plants a wasm carrying the marker in a temp dir and requires `check_wasm` to refuse it; (b) copies the module to a temp dir, proves the clean copy passes `check_deps` (control), then plants a `//go:build wasip1` file in package main importing `providertest` and requires a refusal with the "in the wasm import graph" message. |
| R2 | Info | The contract suite's `not_supported` branch is not exercised (the fake supports all 9 ops). | Accepted until a real provider with gaps exists (Tester noted the same). |

## Verification (Reviewer, 2026-12-01)

- `shellcheck scripts/check-no-fake-provider.sh scripts/check-no-fake-provider.test.sh`: clean.
- `bash scripts/check-no-fake-provider.test.sh` (private GOCACHE): all five
  lines ok, including the two new refusals and the real-tree guard (wasm built).
- Mutation on a temp copy: guard's wasm check replaced by `if false` ->
  self-test FAILS "check_wasm accepted a wasm that carries the marker";
  guard's import check replaced by `if false` -> self-test FAILS
  "check_deps accepted a planted providertest import". The new cases bite.
- Tester's runs stand: `go test -tags tsefake ./src/internal/...` ok, vet
  clean, mutation of `Cancel` caught by the contract suite.
- Not re-run: full `go test ./...` (wasmrun, slow under load) — the Go code
  is unchanged since Dev's and Tester's green; CI runs it.

## Verdict

Ready to commit. `check-version-bump.sh` against a real BASE..HEAD runs after
the commit (needs one).

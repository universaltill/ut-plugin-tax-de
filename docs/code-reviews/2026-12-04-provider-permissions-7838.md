# Review: provider-scoped sandbox grant for fiskaltrust, v0.16.0 (ut-docs#7838, epic #7812)

Date: 2026-12-04. Branch: `feat/7838-provider-permissions`. Author: Sonnet 5.5 (Dev).
Combined Tester + Reviewer: Fable 5.2, separate agent, fresh context.
Verdict: **approve after fixes**. **Do not merge before the core release 0.36.10
is out**: the merge auto-tags and publishes v0.16.0.

Germany stays shadow/test only. No compliance claim. The real fiskaltrust
sandbox was not called by any test.

Pre-flight: manifest field: both mirrors exist (core `internal/plugins`,
ut-cloud `pkg/manifest` + `signing.CanonicalManifest`), `reference/plugin-manifest.md`
and the ADR-0226 note are updated in ut-docs (same card). README and CLAUDE.md:
updated. Locales: no new key. Help: n/a (the till's help topic is in core).
Review record: this file.

## What shipped

- `manifest.json` 0.16.0: `provider_permissions: {"fiskaltrust":
  ["net:possystem-api-sandbox.fiskaltrust.eu"]}`. No fiskaltrust line in the
  plain `permissions`, no production host. `min_pos_version` 0.36.10.
- `fiskaltrust.SandboxHost` is the single source of the host name; a test
  pins the manifest grant to it.
- README, CLAUDE.md and the header of `src/fiscaltrust.go` describe the grant.

## Findings

| # | Sev | Finding | Status |
|---|---|---|---|
| P1 | High | `min_pos_version` stayed 0.36.8 and the docs said an older core "ignores the unknown field" and answers `not_permitted`. That is true only for an unsigned developer build. A core before 0.36.10 **refuses the marketplace-signed 0.16.0** (its signature check re-marshals the manifest without the field) and keeps the version it has. | Fixed: `min_pos_version` 0.36.10, `TestWP3_ManifestWiring` pins it, README / CLAUDE.md / source comment corrected. ut-cloud now refuses an upload that uses the field below 0.36.10. |
| P2 | Info | `scripts/validate.sh` does not know `provider_permissions`. | Accepted: it does not reject unknown fields; core and ut-cloud validate the field. |
| P3 | Info | Nothing withholds 0.16.0 from an older till at delivery (the catalogue filter does not read `min_pos_version`, ut-docs#3288). The old till's signature refusal is the safeguard: the update fails there with a signature error and 0.15.0 stays. | Open, reported on the card (not a plugin change). |

## Verification

- Old core, exact behaviour: v0.36.9 `ManifestVerifier.VerifyManifest` on the
  0.16.0 bundle signed with a throwaway test key by the ut-cloud signer:
  `manifest signature verification failed; manifest content signature
  verification failed`. Control: the same bundle with only the field removed,
  signed the same way, verifies on v0.36.9. The installer verifies in a
  scratch directory before the installed plugin is touched.
- New core: the same signed bundle imports with the signature verified
  (in-process and through a running till's `POST /api/plugins/import-from-file`).
- End to end, in process: this build's wasm in the real core runtime, with the
  sandbox host name routed to a local TLS stand-in built on `ftstub`
  (certificate for the sandbox host, fake credential). fiskaltrust + sandbox:
  Test answers `ok`, a test sale is `approved` with evidence carrying the stub
  marker. Provider none, hardware, wrong-case provider, environment
  production / `Sandbox` / empty, or the row revoked: Test answers
  `not_permitted`, the sale answers `unreachable` with no evidence, and the
  stand-in receives nothing. The token never appears in an answer.
- Gate (after the fixes): `GOOS=wasip1 GOARCH=wasm go vet ./...`,
  `go vet -tags tsefake ./src/internal/...`, `gofmt -l .` (empty),
  `go test ./... -count=1` (all ok, wasmrun 90 s),
  `go test -tags tsefake ./src/internal/...`, `scripts/build.sh`,
  `check-no-fake-provider.sh` and `.test.sh`, `validate.sh` (ok v0.16.0),
  `guard-plugin-i18n.sh`, `package.sh`, `check-version-bump.test.sh`: all pass.

## Not covered

- No call to the real fiskaltrust sandbox (no owner credential at the till).
- A real till binary cannot be pointed at a stand-in (system DNS and roots),
  so the Connect screen was not driven in a browser against this plugin.

## Release order

1. Core 0.36.10 released. 2. Merge this PR (auto-tag v0.16.0, publish).
3. Owner-supervised sandbox run.

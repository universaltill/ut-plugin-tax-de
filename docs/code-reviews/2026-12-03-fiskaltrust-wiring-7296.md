# Review: fiskaltrust adapter wiring (WP3), plugin v0.15.0 (ut-docs#7296, epic #7812)

Germany shadow/test only; no compliance claim; sandbox not yet run. Ships after the core release carrying `fiscal_credential_get` (v0.36.8, universal-till#2890).

Author Sonnet 5.5; reviewer Opus 5.5 (fresh); tester Sonnet 5.5 (full local gate in a copy, independent byte-identity check against origin/main's wasm, token-leak probe on 12 paths).

Shipped: `src/fiscaltrust.go` (credential import, `http_request` Doer, failed-mode flag store, fiskaltrust sign and `fiscal.provider.status.ask` test/recover), `src/main.go` selection (record provider `fiskaltrust` -> adapter; -1/-2/other provider -> fiskaly path untouched), manifest 0.15.0 (`fiscal:credential`, the status hook, `min_pos_version` 0.36.8; NO fiskaltrust `net:` grant and no `provider_permissions`, ADR-0226 amendment H1: the provider-scoped grant seam is not built, so on a real core Test answers `not_permitted` and signing answers `unreachable` until it lands), README/CLAUDE.md.

| ID | Finding | Outcome |
|---|---|---|
| H-1 | Failed-mode flag could never clear on a real core: `storage_set` with a zero-length value is stored as NULL into a NOT NULL column (-3) | fixed: Delete writes the non-empty marker `cleared`, read as unset; the wasmrun stub now rejects empty values like the real host, test fails on the old code |
| M-1 | One `permission_denied` audit row per sale on every DE till not using fiskaltrust (core answers -2) | core fix universal-till#2893 (answer -1 first when nothing is stored); plugin works with 0.36.8 meanwhile, one extra audit row per sale until that fix is released |
| L-1 | Status ask has no plugin-side http deadline: a hang shows `timeout`, not the diagnosed `transport` step | accepted; follow-up card (core: early deadline for this event) |
| L-2 | Help line "signing then stops" after removing the token is true only when no fiskaly settings remain | accepted, wording card |
| nits | sandbox host reported though not a granted host (core filters); refused recovery shows `parse`; manifest description names fiskaly only | accepted |

Verified: record JSON, buffer ABI codes, status ask envelope and steps, 4 KiB cap, ordering, operation-id idempotency, no fabricated evidence, no token/account id in logs, storage, stdout, Reason codes (12-path probe). `go vet` (host, wasip1, tsefake), `go test ./...`, `-tags tsefake`, `scripts/build.sh`, `validate.sh`, `guard-plugin-i18n.sh`, `check-no-fake-provider` (+ test), version-bump guard in a copy: pass. Not run: real core end to end, the real sandbox (owner-supervised run still owed).

Pre-flight: README/CLAUDE.md `updated` (status stays shadow/test only); manifest version `updated` (0.15.0); host-function reference `updated` in ut-docs#7820; en.json `n/a` (no new labels).

Verdict: approved after H-1 fix.

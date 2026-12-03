# Code review: fiskaltrust cloud CashBox adapter, WP1 (ut-docs#7296, epic #7812)

- Date: 2026-12-03
- Repo / branch: `ut-plugin-tax-de`, `feat/7296-fiskaltrust-cloud-adapter` (uncommitted diff + untracked `src/internal/tseprovider/fiskaltrust/`)
- Reviewer: independent combined Reviewer (Fable), not the Dev or Tester agent. Nothing was fixed by the reviewer.
- Verdict: **CHANGES REQUESTED** (F1-F4 before commit; F5-F11 fix now or card before WP3 wiring)

## What shipped

- New package `src/internal/tseprovider/fiskaltrust/` (`api.go`, `client.go`, `provider.go`, `sale.go`, `mapping.go`, `ftstate.go`, `store.go`, tests, `ftstub/stub.go`, swagger sha256 pin).
- `tseprovider.Sale` gains optional `Moment`, `ReceiptRef`.
- `scripts/check-no-fake-provider.sh` (+ `.test.sh`) deny `fiskaltrust/ftstub` (import graph + marker).
- `manifest.json` version 0.14.2 -> 0.14.3 only. README status row, CLAUDE.md provider notes.

## Verification run (on a `mktemp -d` copy; worktree untouched)

| Gate | Result |
|---|---|
| `GOOS=wasip1 GOARCH=wasm go vet ./...`, `go vet -tags tsefake ./src/internal/...` | clean |
| `gofmt -l .` | clean |
| `go test ./...` | all ok (incl. `wasmrun`) |
| `go test -tags tsefake ./src/internal/...` | ok |
| `go test -race ./src/internal/tseprovider/...` | ok |
| `scripts/build.sh`, `check-no-fake-provider.sh`, `check-no-fake-provider.test.sh`, `validate.sh` | ok |
| Release wasm contains `fiskaltrust.eu` / `ft_failed_mode` strings | 0 hits: adapter is not linked, stub not reachable |
| Swagger pin | `shasum -a 256 temp/fast-1203/swagger/swagger.yaml` = pinned `bb29ada6...fc5d15` |
| Manifest diff | version line only; no hook, permission or `net:` change |

Mutation checks (tests must fail): 5xx -> cannot-sign, signature not required, sign ignores ftState, late flag on sale, late flag on zero receipt, logger prints Config, op id not stable, QR bound removed, zero receipt clears flag on failure: **all killed**. The existing tests are not vacuous.

Adversarial probes (throwaway test in the copy) produced the findings below; each "proven" line is an observed output.

## Findings (ranked)

### F1 HIGH: a 400 for a non-content fault answers `cannot-sign` (`mapping.go:44-49`, `:64-81`)
`isContentProblem` is a substring match over title/detail/code with generic tokens (`amount`, `quantity`, `ftreceiptcase`, `cbreceiptmoment`, ...). Proven:
- `{"title":"Too many requests: amount of calls exceeded"}` -> `cannot-sign/ft_rejected_content`.
- `{"detail":"x-operation-id already used with a different body (cbReceiptMoment differs)"}` -> `cannot-sign`. This is the retry of a sale whose first request DID sign (response lost) with a different clock moment (F9): core would refuse and reverse a sale that holds a real TSE signature (ADR-0136).
- `{"detail":"Queue not started; ftReceiptCase initial-operation required"}` (device/config fault) -> `cannot-sign`.
- The same 400s through `MapEcho` and `MapZero` -> `Status()` and `ZeroReceipt()` return `cannot-sign`, which is not a sale at all.
Breaks the plugin rule "cannot-sign only for a real refusal of THIS sale; auth/device faults are unreachable". The swagger gives no 400 taxonomy ([U]) and says 400 also covers a missing `x-operation-id`. Ask: until the sandbox run settles it, map every 400 to `unreachable` (or at least: never `cannot-sign` from echo/zero, drop the generic tokens, and never when the text also names the operation id / queue / cashbox). `ProblemDetails.errors` (ASP.NET validation shape) is not read, so a real field-level rejection is currently missed while free text is trusted.

### F2 HIGH: zero receipt is `ok` without any evidence and clears the failed-mode flag (`mapping.go:108-122`, `provider.go:181-183`, `api.go:100`)
`FtState` is a plain `uint64`, so an absent field reads as 0 = healthy. Proven: `MapZero(200, "{}")`, `"null"`, `{"ftSignatures":null}` and an Austrian state `0x4154_2000_0000_0000` all return `ok`; `ZeroReceipt` on a `{}` body returned `ok` and deleted `ft.failed_mode_since`. A proxy/captive-portal/empty 200 therefore "recovers" the till. Same root cause weakens `MapSign` (missing `ftState` + signature items -> approved). Ask: `FtState *uint64` required, country nibble must be `0x4445`, require `ftQueueItemID` and `cbReceiptReference` equal to the reference we sent (on `/sign` for a sale too: today a response for another receipt would be accepted as this sale's evidence). Add table rows for `{}`, `null`, missing ftState, wrong country.

### F3 HIGH (before any wiring; cheap to fix now): return mapping contradicts the pinned swagger's own refund examples (`sale.go:54-80`)
Swagger examples `SignRequestReceipt_Sale_Refund_2/4`: refund charge items carry `Quantity: -1` and a negative `Amount`, the pay item also carries the `0x0002_0000` flag (`35184372219905/909`), a full refund sets receipt-case flag `0x0100_0000` (`35184388866049`) and both set `cbPreviousReceiptReference`. The adapter sends `Quantity: 1`, amounts verbatim, no flag on pay items, plain POS receipt case, no previous reference. Proven body for a return: `{"Quantity":1,...,"Amount":11.90,...}` with only the charge-item flag. Risk: fiskaltrust signs a refund as a positive sale, which is irreversible. This is [Q] from the pinned file, not only [U]. Ask: either align with the examples, or answer `unreachable/ft_unmapped_sale` for `SaleType == "return"` until the sandbox run proves the shape. `TestFinish_ReturnSetsDirectionFlag` asserts the current (unproven) shape.

### F4 MEDIUM: `json.Marshal` error ignored, an empty body is POSTed under the sale's operation id (`provider.go:141`, `sale.go:12`)
`decimalRE` accepts leading zeros (`007.00`); `json.Number` refuses them. Proven: `Finish` with amount `"007.00"` sent 1 request with `bodyLen=0` under the sale's real op id. The comment "cannot fail: validated json.Numbers" is wrong. Ask: check the error (`ft_unmapped_sale`, send nothing) and tighten the regex to the JSON number grammar. Same ignored error at `provider.go:171` and `:197` (cannot fail today, but check anyway).

### F5 MEDIUM: any non-zero global ftState flag is `unreachable` even when full TSE evidence is present (`ftstate.go:14-31`, `mapping.go:93-97`)
The only response examples in the pinned swagger (`ftState: 4707422694881099784` = `0x..._0008`) carry flag `0x08` on a normally signed receipt with its QR. With the DE equivalents (`0x08`, an informational `0x40`), a receipt the TSE really signed is declared unsigned and printed with the "TSE failed" notice, and the till disagrees with fiskaltrust's record for good (core never re-asks, ADR-0056). Not fabrication, so fail-safe on approval, but a false statement in the other direction. Also: the country code and local flags are ignored (`0x4154...` reads as healthy, proven). Ask: record as an explicit sandbox-run item in the [U] list and in the README row ("which flags coexist with a valid signature"); do not wire before it is answered.

### F6 MEDIUM: no size bound on anything read from the response (`mapping.go:136-197`)
Proven: a response with 5 MB `Signature`, `SignatureAlgorithm` and serial is `ok` and returned in `Evidence` (then stored/printed by core). Only the QR is bounded. No cap on body length or `ftSignatures` count either. Ask: cap body (e.g. 256 KiB) before `Unmarshal`, cap each evidence field and the item count; over-bound -> `ft_evidence_missing`.

### F7 LOW-MEDIUM: `Config`/`Provider` print the token under `%v` (`provider.go:18-35`)
Proven: `fmt.Sprintf("%+v", provider)` contains the access token. The spy-logger test only covers the adapter's own log line. WP3 wiring code is one `logf("%v", cfg)` away from a leak. Ask: a `secret` string type with `String()/GoString()/MarshalJSON` returning `[redacted]`, plus a test. `Request.Header` has the same exposure for any Doer that logs a request.

### F8 LOW: header values are not validated (`provider.go:94`, `:104-110`)
Proven: `CashBoxID: "cb\r\nX-Evil: 1"` is passed verbatim to the Doer. Ask: precheck that CashBoxID/PosSystemID are UUIDs and the token has no control characters (`ft_no_credential`), so header injection does not depend on the future host wrapper.

### F9 LOW: zero `Sale.Moment` falls back to the clock, so a retry is a different body under the same op id (`sale.go:36-39`)
Proven: two `Finish` calls for the same sale without a moment -> same op id, different bodies. The code comment says "wiring should always set it". Combined with F1 this is the path to a wrongly reversed signed sale. Ask: refuse a zero Moment (`ft_unmapped_sale`) instead of guessing. `ZeroReceipt` with empty `ref` uses a per-second reference: a lost response + second press makes a second zero receipt (acceptable, but say so).

### F10 LOW: state and op semantics
- `Status()` returns `Usable: true` while `ft.failed_mode_since` is set (proven); warnings carry `failed_mode` but `Usable` should be false. The flag is cleared only by a zero receipt, never by a later healthy sign.
- `Cancel` answers `OK` for any id, including a sale already signed, and is listed in `Supports`: nothing is cancelled. `NotSupported` is the honest answer.
- A sale with no VAT rows and no payments is sent as a POS receipt with empty items (proven); should be `ft_unmapped_sale`.
- 429/204/3xx -> `ft_http_other` (fine, unreachable).

### F11 LOW (docs)
- CLAUDE.md "a retry replays the original answer and never makes a second signature": true only for a request that arrived. A re-ask of a request that never arrived would create the FIRST signature late (old `cbReceiptMoment`, TSE time now, no late flag). The adapter has no staleness guard; ADR-0056 compliance rests on core never re-asking. Say so in CLAUDE.md so WP3/reconcile work does not call `Finish` again.
- README/CLAUDE.md/package doc: no compliance overclaim found; "stub-tested, not wired, no sandbox run", ADR-0040 wording present. Add F3/F5 to the [U] list in the README row.

## Checked and found sound

- Kind mapping for transport error, 401/403, 409/422, 5xx, non-JSON, missing/unparseable evidence: all `unreachable`; evidence is zero on every non-OK (contract suite passes).
- Late-signing flag is never set on sale or zero receipt (mutation killed). `/echo` body cannot be `Message: null` (plain string field).
- Operation id: UUIDv5 over a fixed namespace with distinct prefixes (`sign|`, `zero|`, `echo|`, `pay|`); stable across provider instances; no collision between kinds.
- Token: only in the header; Reasons are fixed codes; Doer error text and ProblemDetails text are never copied; Store receives only the RFC 3339 failed-mode time.
- Time: request moment is `UTC().Format(RFC3339)`; evidence times parsed with offset and normalised to UTC (`+05:00` input -> `05:00:00Z`, proven); zone-less times are rejected.
- Integers: `ftState` negative / float / string / overflow -> decode error -> `ft_evidence_missing`; negative counters rejected; no nil dereference found on `null`, `[]`, empty body.
- Stub: not in the wasm import graph, marker absent from `bin/plugin.wasm`, both guard fail-paths exercised by the `.test.sh`.
- No `os` file writes, no cwd-relative paths, no real shop/client names, no secret literals (the sandbox PosSystemId is declared non-secret in the design).

## Pre-flight
Pre-flight: diff scope confirmed against design WP1 file list (design's `zeroreceipt.go` is folded into `provider.go`, `sale.go` added: acceptable); manifest version-only; no i18n/UI/help surface; no ADR contradicted by the diff as written, F1 contradicts the plugin CLAUDE.md cannot-sign rule and ADR-0136 intent.

## Deferred / cards
- F5 (flags coexisting with a signature), F3 exact DE return shape, 400 taxonomy, DE response shape: owner-supervised sandbox run (#7296 AC4).
- F7 secret type and F8 validation may land with WP3 if not fixed now, but must precede any wiring.

## Re-review (2026-12-03, fresh independent reviewer, Opus 5.5; nothing fixed by the reviewer, worktree untouched)

Gates on a `mktemp -d` copy: `GOOS=wasip1 GOARCH=wasm go vet ./...`, `go vet -tags tsefake ./src/internal/...`, `gofmt -l` clean; `go test ./...` (incl. wasmrun), `go test -tags tsefake ./src/internal/...`, `go test -race ./src/internal/tseprovider/...` ok; `check-no-fake-provider.sh` + `.test.sh`, `build.sh`, `validate.sh` (v0.14.3) ok; release wasm has 0 `fiskaltrust.eu`/`ft_failed_mode` strings.

Fix verification (throwaway probe tests in the copy):
- F1 holds: free-text 400s -> `ft_bad_request`; `/sign` cannot-sign only with a non-empty `errors` map whose every key is a ChargeItems/PayItems path (`$.` prefix handled); one non-content key, empty map, `errors:null`, >256 KiB body -> unreachable; `/echo` and zero receipt never cannot-sign.
- F2 holds: `{}`, `null`, missing ftState, Austrian country, missing ftQueueItemID, foreign/empty `cbReceiptReference` -> `ft_evidence_missing` on sign and zero; zero receipt no longer clears the flag on those.
- F3 holds (`return`, also `RETURN`, -> `ft_unmapped_sale`, nothing sent). F4 holds (`decimalRE` = JSON grammar, `1e3`/`007.00` refused, Marshal errors checked). F8 holds (CRLF/space/DEL/non-ASCII/257-char token, non-UUID box/possystem -> `ft_bad_credential`, nothing sent). F9 holds (zero/near-zero Moment refused). F10 holds (Cancel NotSupported, empty sale refused, Usable=false in failed mode). F11 docs fixed (README row + CLAUDE.md staleness note).
- F6 partially: body/item-count/field caps work, but see R1. F7 partially: see R2.

New / remaining findings:
- **R1 MEDIUM (new, introduced by the F6 fix)** `mapping.go` `parseEvidence`: the 128-byte cap applies to EVERY signature item, including types the adapter never reads. Proven: stub DE response plus one extra unread item (type `0x4445_2000_0010_0014`, 129 or 300 bytes) -> `unreachable ft_evidence_missing`; 100 bytes -> ok. Real DE answers carry informational items (process data `Beleg^...^...:Bar` grows with VAT rates/payments, certificate-like items), so a receipt the TSE really signed would be declared unsigned and never re-asked (ADR-0056). Fix: bound only the fields read (QR/signature/public key at `maxDataBytes`, short ones at `maxShortBytes`); ignore unknown items whatever their size (body cap 256 KiB + 64-item cap already bound them). Add a test row.
- **R2 LOW-MEDIUM (F7 incomplete)** `Provider.Format` has a pointer receiver, and fmt cannot call `Secret`'s methods on unexported fields. Proven token leaks under %v %+v %#v %s %q %x: `*p` / a struct holding `Provider` by value; any struct holding `Config` or `Request` in an unexported field (likely WP3 shape, e.g. `type dispatcher struct{ cfg fiskaltrust.Config }`); `log.Println(cfg, *p)` (cfg redacted, *p leaks); `json.Marshal(Request)` (no MarshalJSON). `TestSecret_RedactedUnderEveryFormat` covers only `cfg`, `&cfg`, `*Provider`, `req`, so its name overclaims. Fix: make the stored token unprintable by reflection (e.g. `Secret` as a struct holding an unexported pointer/closure, which fmt prints as an address), value-receiver `Format` on `Provider`, `MarshalJSON` on `Request`; extend the test with by-value / unexported-field / JSON cases. Must land before any wiring.
- **R3 LOW** `isContentProblem` prefix match has no path boundary (key `ChargeItemsCaseUnknownQueue` -> cannot-sign) and accepts `{"errors":{"cbChargeItems":null}}` (no message) as a content refusal. A structured operation-id-reuse error keyed on `cbChargeItems` is still cannot-sign: safe only because the body is now deterministic, so wiring must pass the same `ReceiptRef`/VAT/payments on a retry. Tighten to prefix followed by end, `[` or `.`; require at least one message; note the retry-body invariant in CLAUDE.md.
- **R4 LOW (doc/contract)** `tseprovider.Sale.Moment` comment (`provider.go`) still says a provider that gets the zero value "uses its own clock"; fiskaltrust now refuses it. `providertest.FixtureSale` has no Moment and the contract test wraps the adapter in `momentFiller`, so the contract suite no longer runs the adapter unmodified. Give `FixtureSale` a Moment (or state in the contract that Moment is required) and drop the wrapper.
- **R5 nit** the failed-mode flag (and `Usable=false`) survives a later healthy `/sign` until a zero receipt is sent; consistent with the documented design, worth one line in CLAUDE.md.

Re-review verdict: **CHANGES REQUESTED** (R1 must be fixed: a new false "unsigned" path; R2 is small and belongs in the same pass; R3-R5 may be epic checklist lines before WP3 wiring).

Pre-flight: walked PREFLIGHT.md; WP1 only, not wired, no sandbox run.

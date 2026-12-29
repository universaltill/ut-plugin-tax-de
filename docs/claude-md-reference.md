# Full text of the rules before 2026-12-29

`CLAUDE.md` is the short version that is loaded every time. The rules below still apply where the short version says nothing; where the two differ, `CLAUDE.md` wins.

# ut-plugin-tax-de — notes

A WASM (`GOOS=wasip1 GOARCH=wasm`) plugin implementing Germany's KassenSichV
fiscal requirements: TSE signing via fiskaly's Cloud-TSE ("SIGN DE") API
(`canonical_type: tax`, hooks `fiscal.sign.ask`) + DSFinV-K export via
fiskaly's DSFinV-K API (`canonical_type: tax`, second `entries[]` item typed
`export`, per ADR-0025's guidance to map both onto ADR-0002's existing
taxonomy in one manifest rather than invent a new type). First fiscal
compliance plugin built, per `ut-docs` ADR-0025 ("Country-specific tax rates
and fiscal compliance") and its "Real-world precedent" section: SumUp itself
delegates TSE signing to fiskaly rather than building it in-house, so this
plugin follows the same shape rather than inventing one.

## Status: SIGN DE's API contract confirmed 2026-08-18; DSFinV-K still a skeleton

SIGN DE (TSE signing) was verified 2026-08-18 against a real fiskaly TEST
sandbox — see `src/main.go`'s package doc comment and README.md's status
table for exactly what that proved and what it didn't. Two real bugs were
found and fixed by that test: `signDEBase` pointed at a dead host
(`kassensichv.io`, now 404s everywhere — corrected to
`kassensichv-middleware.fiskaly.com/api/v2`), and `parseSignResponse` read
the signature from a response shape (`tss_tx_result.signature.value`) that
doesn't match fiskaly's real payload (`signature.value`, top-level) — that
second bug alone would have made every real sign attempt silently fail even
once the host was fixed.

**This IS now the till's real TSE signer (2026-08-19, ut-docs#818).**
Superseding the previous note here, which said the opposite: `manifest.json`
now declares **`fiscal.sign.ask`** — core's actual TSE-signing extension
point (ADR-0041/0044/0048; blocking, exclusive between signer plugins,
persists evidence, renders it on the receipt, gates the ADR-0048
system-of-record check — see `ut-docs/reference/contracts/fiscal-sign-ask.md`
and `universal-till/internal/pages/fiscal_sign_hook.go`). Core therefore
sees a fiscal signer installed; previously it saw **zero**, so every sale
took the `fiscalSignNoSigner` path no matter how well the fiskaly call
worked.

**ADR-0055 decided signing stays in THIS plugin.** ADR-0044 Decision 3 had
called for splitting signing into a separate `ut-plugin-tax-fiskaly` repo;
that is withdrawn. If a second backend is ever needed it becomes a
**config-selected provider inside this plugin**, not a new repo — which is
why the pure mapping lives in `src/fiscalsign` (the provider seam) rather
than inline in `main.go`. One real limit is recorded in that ADR: a
*hardware* TSE (Swissbit) still cannot live here, because it needs
`runtime:"go"` for raw USB and this plugin is `wasm`; that is the moment to
split, and it is blocked on #605 regardless.

**`sale.completed` was REMOVED**, along with this plugin's own
`unsigned_queue`. An earlier draft kept both hooks; an independent review
proved that combination corrupts every successful sale — core fires
`fiscal.sign.ask` at tender and `sale.completed` after, `txID` is
deterministic per sale, so the second hook re-`PUT`s an already-`FINISHED`
fiskaly transaction, gets a 400, and then writes a false "fiskaly was NOT
reached" log, overwrites `tse_result:<sale_id>` from signed to failed, and
adds a permanent queue entry (queue grows to 200, then costs 200 failing
round-trips per sale). Core now owns the whole failure surface properly
— journal marker, receipt notice, operator alert, background re-ask with
`retry: true` — so a private retry loop was redundant as well as harmful.
**Do not re-add `sale.completed` for signing.**

**The plugin signs only a receipt whose halves agree**
(`fiscalsign.BuildReceipt`, ut-docs#833). fiskaly renders `standard_v1`
into DSFinV-K's `Beleg^<gross per VAT rate>^<per payment type>`, whose
halves must be equal. A whole-bill discount is split across rates by goods
gross — a single-purpose voucher takes no share, contract 1.14.1; each share capped at its band's goods, contract 1.15.0 (Rabatt); an employee tip goes in `NULL` (TrinkgeldAN); a business tip
follows the `tip_business_vat_treatment` setting (TrinkgeldAG); service
charge is already in `vat_breakdown` — its per-band part (contract 1.16.0) is taken out before the discount is weighted and capped, then added back (ut-docs#4300). Anything else that doesn't reconcile
answers **`cannot-sign`** — a TSE signature is irreversible. Don't add a
treatment without the research on ut-docs#833 behind it.

**Tax-inclusive vs tax-exclusive: read `tax_inclusive` (contract 1.2.0),
else INFER — getting it wrong is catastrophic.** A pre-1.2.0 core sends no
flag, but core fills
`vat_breakdown` differently depending on it (`buildFiscalSignPayload` +
`pos.ComputeTaxBasisPoints`):

| pricing | `net` holds | gross is |
|---|---|---|
| exclusive | true net | `net + tax` |
| **inclusive** (German norm) | **already the gross** | **`net`** |

`fiscalsign.BuildReceipt` uses the flag when present, else deduces which
reading reconciles against `total` (after the sale discount), which is authoritative — not a guess, and zero-rated lines give the
same answer either way. An earlier draft of this code assumed exclusive
unconditionally; combined with the balance check that would have **refused
to sign every ordinary German sale**, which is worse than the bug it fixed.
Do not "simplify" this back to `net + tax`.

## Status: SIGN DE's API contract confirmed 2026-08-18; DSFinV-K still a skeleton

SIGN DE (TSE signing) was verified 2026-08-18 against a real fiskaly TEST
sandbox — see `src/main.go`'s package doc comment and README.md's status
table for exactly what that proved and what it didn't. Two real bugs were
found and fixed by that test: `signDEBase` pointed at a dead host
(`kassensichv.io`, now 404s everywhere — corrected to
`kassensichv-middleware.fiskaly.com/api/v2`), and `parseSignResponse` read
the signature from a response shape (`tss_tx_result.signature.value`) that
doesn't match fiskaly's real payload (`signature.value`, top-level) — that
second bug alone would have made every real sign attempt silently fail even
once the host was fixed.

**This IS now the till's real TSE signer (2026-08-19, ut-docs#818).**
Superseding the previous note here, which said the opposite: `manifest.json`
now declares **`fiscal.sign.ask`** — core's actual TSE-signing extension
point (ADR-0041/0044/0048; blocking, exclusive between signer plugins,
persists evidence, renders it on the receipt, gates the ADR-0048
system-of-record check — see `ut-docs/reference/contracts/fiscal-sign-ask.md`
and `universal-till/internal/pages/fiscal_sign_hook.go`). Core therefore
sees a fiscal signer installed; previously it saw **zero**, so every sale
took the `fiscalSignNoSigner` path no matter how well the fiskaly call
worked.

**ADR-0055 decided signing stays in THIS plugin.** ADR-0044 Decision 3 had
called for splitting signing into a separate `ut-plugin-tax-fiskaly` repo;
that is withdrawn. If a second backend is ever needed it becomes a
**config-selected provider inside this plugin**, not a new repo — which is
why the pure mapping lives in `src/fiscalsign` (the provider seam) rather
than inline in `main.go`. One real limit is recorded in that ADR: a
*hardware* TSE (Swissbit) still cannot live here, because it needs
`runtime:"go"` for raw USB and this plugin is `wasm`; that is the moment to
split, and it is blocked on #605 regardless.

**`sale.completed` was REMOVED**, along with this plugin's own
`unsigned_queue`. An earlier draft kept both hooks; an independent review
proved that combination corrupts every successful sale — core fires
`fiscal.sign.ask` at tender and `sale.completed` after, `txID` is
deterministic per sale, so the second hook re-`PUT`s an already-`FINISHED`
fiskaly transaction, gets a 400, and then writes a false "fiskaly was NOT
reached" log, overwrites `tse_result:<sale_id>` from signed to failed, and
adds a permanent queue entry (queue grows to 200, then costs 200 failing
round-trips per sale). Core now owns the whole failure surface properly
— journal marker, receipt notice, operator alert, background re-ask with
`retry: true` — so a private retry loop was redundant as well as harmful.
**Do not re-add `sale.completed` for signing.**

DSFinV-K export is unchanged and still fully unverified — every endpoint
in `src/main.go` for it is grounded in fiskaly's **public** documentation
(developer.fiskaly.com, kassensichv.net) but flagged
`NEEDS SANDBOX VERIFICATION` in its doc comment. It still points at the now-
confirmed-dead `kassensichv.io`, and per `fiskalyparse.DsfinvkBase`'s doc
comment may need a genuinely different host from SIGN DE's — do not assume the
2026-08-18 fix carries over. README.md has the full
honest-status table ("researched, not tested" vs. "confirmed") — read it
before touching this code, and keep both README.md and this file in sync
with reality as verification happens (don't let a `NEEDS SANDBOX
VERIFICATION` comment get resolved in code without also updating the README
row it corresponds to).

## The offline-first tension — RESOLVED (2026-08-19), do not re-open casually

**This section previously described a real architectural dead end. It no
longer applies**, and is rewritten rather than deleted so the reasoning
isn't lost.

The old problem: `sale.completed` was non-blocking and fired *after* the
sale completed, so the plugin had **no architectural way to block, reverse
or even declare** a sale when fiskaly was unreachable — exactly the open
question ADR-0025 flagged and refused to resolve. The plugin worked around
it with a private `unsigned_queue`.

The resolution is ADR-0044 Decision 1 plus ut-docs#818: the plugin now
answers **`fiscal.sign.ask`**, a *blocking* tender-phase point with a
3000 ms budget and a `proceed-and-declare` failure policy. Core, not the
plugin, now guarantees the whole failure surface — audit-journal marker,
receipt outage notice, operator alert, and background re-ask. A failure is
therefore declared and visible, never silent, and the sale still never
blocks on connectivity (ADR-0003 intact). The private queue is gone.

**Two hard rules survive and must not regress:**

1. **Never fabricate a signature.** `approved` is only ever answered after
   a real 2xx carrying a real `signature.value`. Don't add a path that
   marks a sale signed without one.
2. **Never sign a receipt already known to be wrong.** If the VAT side and
   the payment side can't be made to balance, refuse and answer
   `cannot-sign`. A TSE signature cannot be corrected afterwards, so a
   declared gap beats an irreversible false record. See
   `fiscalsign.BuildReceipt` and ut-docs#833.

## `export` canonical type has no host dispatcher yet

Confirmed against `ut-docs/reference/plugin-manifest.md` and
`universal-till/internal/plugins/types.go`: the plugin engine dispatches
`page`/`button`/`theme` natively; `report`/`export` are registered/listed on
the plugin info card only. `exportDSFinVK` in `src/main.go` is real code
(triggered by a placeholder event, `tax.de.dsfinvk.export.requested`, that
nothing in the host currently publishes), not a stub — but nothing in the
till UI can invoke it yet. Also incomplete on fiskaly's side: a real
DSFinV-K export needs `cashPointClosing` aggregates built from every signed
transaction first, which this plugin does not build (see README "Known
gaps"). Don't remove the doc comments explaining this — they're load-bearing
context for whoever wires the dispatcher up.

## `export` canonical type now has THREE entries (ut-docs#41, #937)

`manifest.json`'s `entries[]` has a second `type: export` item,
`datev-buchungsstapel-export-de`, alongside `dsfinvk-export-de` — and, since
v0.6.0, a third, `paragraph146a-de` (the §146a Abs. 4 AO notification
summary, `src/paragraph146a`). All three answer `export.requested.ask`,
dispatched in `src/main.go` by `payload.EntryKey` — if you add a fourth
export entry, extend that switch, don't just check against one constant
again. Unlike DSFinV-K, the DATEV and paragraph146a paths need no
fiskaly account: it's pure local data transformation (`src/datev`),
returned inline via `content_b64`. Since v0.5.0 (ut-docs#1005) the entry
declares the `eod_closes` entity and the PREFERRED grain is
`datev.BuildFromCloses`: one posting set per archived day-close the host
sends in `eod_closes[]` — one row per (payment method x VAT rate) cell of
that close's own cross-tab plus tip/voucher-liability and cash-skim rows,
Belegfeld 1 = the close's Z-number, built from the ALREADY-ARCHIVED
Z-report JSON so it reconciles to the Z-report by construction. Routing is
on the field's PRESENCE, not its length: a supporting host always sends
`eod_closes` (`[]` when the range holds no archived close — the export
then refuses with a clear "close the day first" error, never silently
switching grain); only a payload with the field entirely ABSENT (a
pre-#1005 host) takes the legacy per-sale grain (`datev.Build` over
`sales[]`, ut-docs#221) — see `src/main.go`'s routing comment before
changing that fallback. The voucher-proceeds and skim-destination accounts
are named directly by `datev_konto_gutschein_zahlung` /
`datev_konto_geldtransit`, never inferred from `datev_konten_by_method`'s
cardinality; and `datev_konto_kasse` must STAY declared in
`manifest.json`'s `settings[]` even though superseded — the host's
`ReconcilePluginSettings` deletes stored rows for undeclared keys on
upgrade, which would destroy a merchant's configured value. See README's
"DATEV Buchungsstapel export" bullet, its SKR03/SKR04 presets section, and
Known gaps #5/#6/#7.

## Code layout

- `src/main.go` — single WASI command, dispatches on the event JSON's
  `type` field (**`fiscal.sign.ask` → `handleFiscalSignAsk`, the real TSE
  signing point**; `tax.rate.ask` →
  `handleTaxRateAsk`, the dine-in/takeaway VAT switch, verified against a
  real wazero run — see README's status table; `charge.policy.ask` →
  `chargepolicy.DE()`, Germany's service-charge/tip policy, ut-docs#974;
  `export.requested.ask` →
  `handleDSFinVKExport` or `handleDATEVExport` depending on `entry_key`).
- `src/fiscalsign/` — the pure, host-independent half of the
  `fiscal.sign.ask` answerer: contract wire types, and the VAT/payment
  bucket mapping onto fiskaly's `standard_v1` schema. Its own package with
  no wasip1 tag, so `go test ./src/fiscalsign/...` runs on the host —
  `main.go` itself cannot be unit-tested at all (`//go:wasmimport`). Also
  the provider seam ADR-0055 requires: this is the fiskaly-shaped part a
  future config-selected second provider would replace. **Three invariants
  are pinned by tests and must not regress**: the amount signed per VAT
  bucket is GROSS (`net + tax`, not net — sending net under-declares every
  sale), a payment's tip is counted exactly once in its signed total, and `sale_type`
  ("sale"/"return", contract 1.6.0, ut-docs#1404) reaches `signTransaction`
  and selects a distinct fiskaly `receipt_type` (`RECEIPT` vs
  `RECEIPT_0104`) — the field existed and the branch was already written
  before this repo's `sale_type` fix landed, but nothing populated it, so
  it was silently dead until then. **A fourth (ut-docs#2976, v0.11.0):**
  the payments must sum to exactly `total + Σtip` — contract 1.11.0
  (ut-docs#2571) puts every tip inside its payment's `amount` — else
  `cannot-sign` (`TestBuildReceipt_TipOutsideAmountRefused`,
  `TestFiscalSignAsk_TipOutsideAmountIsCannotSign`). Do not bring back
  the old "tips on top" inference as "more tolerant": the payload has no
  contract version and `min_pos_version` gates nothing (ut-docs#3288), so
  inference cannot be limited to old cores, and it mis-signed a tender
  over-paid by exactly the tip total.
- `src/taxrate/` — the pure, host-independent half of the `tax.rate.ask`
  answerer (ut-docs#1013): the takeaway_rate_overrides lookup that
  produces Germany's (product tax class x consumption mode) VAT matrix.
  Same reason as `src/fiscalsign/` — no wasip1 tag, so
  `go test ./src/taxrate/...` runs on the host, `main.go` cannot be
  unit-tested directly. **One invariant is pinned by tests and must not
  regress**: an override whose basis points equal the line's own rate
  (a "no-op override", e.g. pure coffee at 19% in both modes) still
  answers `ok=true` and must not churn or silently drop across however
  the overrides JSON was last (re)serialized — same failure shape as the
  tax-code equal-pair bug fixed in ut-docs#536, generalized to this
  setting.
- `src/chargepolicy/` — the pure, host-independent `charge.policy.ask`
  answer (ADR-0061, ut-docs#974): a constant that deliberately matches
  core's no-plugin default. `Answer` has no `omitempty` (an absent
  `service_charge_permitted` reads as permitted on core's side) and no
  `Charges` field — core applies ADR-0062 levies verbatim with no merchant
  override, and Germany has none. Don't add one without research behind it.
- `src/auditkey/` — the pure, host-independent `tse_result:*` storage-key
  derivation (ut-docs#1299). Same reason as `src/fiscalsign/`/`src/taxrate/`
  — no wasip1 tag, so `go test ./src/auditkey/...` runs on the host.
  `TSEResultKey` hashes a sale id into one of `RingSize` (256) fixed
  buckets, so plugin storage from this source is capped forever instead
  of growing one key per sale — see `recordResult`'s doc comment in
  `main.go` and README's Known gap #8 for the full story.
- `src/wasmrun/` — test-only. Runs the REAL compiled `plugin.wasm` through
  a real wazero runtime with stubbed host functions, asserting the
  `fiscal.sign.ask` request bodies and the exact stdout JSON for the
  approved and failure paths. Note it explicitly `os.ReadFile`s the
  guest sources: the wasm is built by a subprocess, so without that the
  go command's result cache does not treat `main.go` as an input, and the
  suite will happily cache a PASS across a change that deletes the hook
  (observed for real, 2026-08-19). Don't remove those reads.
- `src/paragraph146a/` — §146a Abs. 4 AO human-readable notification summary
  (ut-docs#937), deliberately its OWN package with no `//go:build wasip1`
  tag (same reason as `src/datev/`), so `go test ./src/paragraph146a/...`
  runs on the host. `Build` groups the host-supplied register rows by
  business location (gross method), refuses on an empty register, and
  never emits a TSE-PIN/PUK field (there is no such field on `Row` at
  all — the incumbent vendor's own output was found to leak both, see
  README's status table).
- `src/datev/` — DATEV EXTF Buchungsstapel file-building logic, deliberately
  its OWN package with no `//go:build wasip1` tag (unlike `src/main.go`) so
  `go test ./src/datev/...` runs on the host with no wasm build — the only
  Go tests this repo has. Never hardcode a real chart-of-accounts number in
  here; `Build` must keep refusing (not guessing) when a tax rate has no
  configured Gegenkonto.
- Host functions imported from module `ut` (see docs repo
  `reference/plugin-host-functions.md`): `log_write`, `settings_get`,
  `storage_get`, `storage_set`, `http_request`. Buffer ABI: data calls
  return the FULL length, retry with a bigger buffer if it exceeds cap;
  negatives are host errors (-1 not found, -2 denied, -3 internal,
  -4 invalid) — same convention as every sibling plugin.
- `net:kassensichv-middleware.fiskaly.com` permission gates the
  `http_request` host function (see
  `universal-till/internal/plugins/wasm_hostfns.go`'s `hostHTTPRequest`) —
  changed 2026-08-18 from `net:kassensichv.io`, which is confirmed dead (see
  Status above); it covers SIGN DE only, NOT DSFinV-K (still on the dead
  host, still unverified — whoever confirms its real host must add its own
  permission here, not assume this one covers it). This is the first-party
  host function ADR-0025 flagged as an open follow-up ("whether TSE signing
  needs a first-party host function... a real question for whoever builds
  ut-plugin-tax-de"); it already existed by the time this repo was built
  (the SumUp plugin uses
  the same mechanism with `net:api.sumup.com`), so no new host-side work was
  needed.
- `countries: ["DE"]` in `manifest.json` — the new `PluginListing` field
  ADR-0025 decision 3 introduces. **Not yet enforced by the marketplace
  schema** (`ut-cloud/pkg/manifest` has no `Countries` field as of this
  writing) — set here as forward-looking metadata per the task that created
  this repo; do not attempt to modify the marketplace repo from here, that's
  tracked separately.

## Provider interface (ut-docs#7294, internal)

- `src/internal/tseprovider/` is the ADR-0226 Decision 3 contract (9 ops, 5
  answer kinds); `providertest/` is its contract suite; `tsefake/` (build tag
  `tsefake`) is a test-only fake that signs nothing real.
- Today's fiskaly client in `src/main.go` is NOT behind it (deferred, ADR-0226
  amendment 2026-11-29 item 3). Selector (WP3, v0.15.0; grant v0.16.0, `src/fiscaltrust.go`):
  `fiscal_credential_get` returns provider `fiskaltrust` -> adapter; -1/-2 or
  another provider -> the fiskaly path untouched (a wasmrun test proves the
  stdout and HTTP calls byte-identical).
- `fiskaltrust/` (ut-docs#7296, WP1) is the fiskaltrust cloud CashBox adapter
  (PosSystem API v2 `/echo`, `/sign`): **wired (v0.15.0), shadow/test only,
  sandbox not yet run**; `src/fiscaltrust.go` builds it per dispatch with an
  `http_request` Doer, sandbox only (production = `ft_no_possystem_id`), and
  answers `fiscal.provider.status.ask` (op `test` = `/echo`, op `recover` = zero
  receipt; steps `no_credential|http_status|auth|parse|transport|not_permitted`).
  **Net grant (v0.16.0, ut-docs#7838): the manifest carries
  `provider_permissions: {"fiskaltrust": ["net:possystem-api-sandbox.fiskaltrust.eu"]}`
  — the sandbox host only, provider-scoped: core counts it only while
  fiskaltrust is the selected provider in sandbox mode. Never add a plain `net:`
  fiskaltrust line (it would be granted for every provider) and never a
  production host (none until a production PosSystemId exists).** **Old cores (< 0.37.1)
  refuse the signed v0.16.0 release** (their signature check re-marshals the
  manifest without the unknown field, so it fails as an invalid signature) and
  keep the version they have (0.15.0); `min_pos_version` is 0.37.1 and
  ut-cloud refuses an upload using the field below it. Only an unsigned
  developer build loads on an old core: the field is ignored, the host refuses
  the call (-2), Test answers `not_permitted` and sign answers `unreachable`.
  `fiskaltrust/manifest_grant_test.go` pins all of this. The token never reaches log_write,
  storage_set or any answer (wasmrun tests). **Compatibility trap:** the build
  imports `fiscal_credential_get`, so it needs core >= 0.36.8 (an older core
  cannot instantiate it; the till's own `min_pos_version` check gates nothing,
  ut-docs#3288). v0.16.0 needs core >= 0.37.1 (see the net grant above). Types in `api.go` are hand-derived from the
  swagger (schema names cited, spec pinned by sha256 in
  `fiskaltrust/testdata/`); `ftstub/` is its test-only stand-in. Facts the
  swagger does not give are marked **[U]** in the code: do not turn one into
  an assumption, settle it in the owner-supervised sandbox run.
  - Failure -> declared unsigned -> zero receipt: every outage, auth, 5xx,
    conflict, failed-mode or missing/foreign-evidence answer is `unreachable`
    with a short `ft_*` reason code (core then declares the sale unsigned,
    ADR-0056). `cannot-sign` (`ft_rejected_content`) ONLY for a `/sign` 400
    whose ProblemDetails has a non-empty structured `errors` map where every
    key is a ChargeItems/PayItems path; free text is never matched and every
    other 400 (rate limit, operation-id reuse, queue not started, config) is
    `unreachable` `ft_bad_request`. A 200/201 is ok only with `ftState`
    present, country 0x4445, a queue item id and `cbReceiptReference`
    mirroring the request. Recovery from
    fiskaltrust's failed mode is the zero receipt (`Provider.ZeroReceipt`,
    `ftReceiptCase 0x4445_2000_0000_2000`), a NEW record signed at its own
    time that clears the `ft.failed_mode_since` flag; it never re-signs sales
    of the outage.
  - **Never sign late (ADR-0056):** the late-signing receipt-case flag
    (`0x0001_0000`) is never sent, a sale keeps ONE operation id (UUIDv5 of
    the sale id) so a retry of a request that ARRIVED replays the original
    answer, and `/echo` never sends `Message: null` (it forces a cloud config
    reset). **This holds only for a request that arrived.** The adapter has no
    staleness guard: calling `Finish` again for a sale whose request never
    arrived would create its FIRST signature late (old `cbReceiptMoment`, TSE
    time now, no late flag). ADR-0056 compliance therefore rests on core
    never re-asking a never-arrived request: wiring and reconcile work must
    NOT call `Finish` again for a sale already declared unsigned.
  - **Retry-body invariant:** a retry of a sale must send the identical body
    (same `ReceiptRef`, `Moment`, VAT rows and payments), because the
    operation id is per sale and fiskaltrust answers a changed body with a
    conflict. Wiring must pass the same values every time.
  - The `ft.failed_mode_since` flag (and `Status` `Usable=false`) survives a
    later healthy `/sign` until a zero receipt is sent: by design (manual
    recovery trigger), not an oversight.
  - The access token is a `Secret` (unprintable by reflection, `Reveal()` only
    for the header) and travels in `Request.Token`, never in `Request.Header`.
  - Not mapped yet, all unreachable `ft_unmapped_sale` with nothing sent:
    `sale_type` `return` (the swagger refund examples use Quantity -1,
    negative amounts, the 0x0002_0000 flag on pay items and
    `cbPreviousReceiptReference`: **[U]**, settle in the sandbox), a zero
    `Sale.Moment` (no clock fallback), an unknown VAT bucket or non-JSON-number
    amount, an empty sale. Header values are validated (`ft_bad_credential`).
  - **[U] sandbox item:** which non-zero global `ftState` flags coexist with a
    valid signature. The swagger's only example shows `0x08` on a signed
    receipt with its QR. Until answered, any non-zero flag is `unreachable`
    (fail safe, never fabricated), which may declare a really-signed receipt
    unsigned. Do not wire before this is answered.
  - The access token goes only in the `x-cashbox-accesstoken` header: never
    in a Reason, a log line, the Store or the evidence (spy-logger test).
  - Production is `NotSupported` (`ft_no_possystem_id`) until a production
    PosSystemId exists.
  - **Initial operation (v0.16.1):** `Provider.Register()` / `Finish` send ONE
    initial-operation receipt (`ReceiptCaseInitialOperation` 0x4445_2000_0000_4001,
    **[U]** until the sandbox run) to a queue answering exactly global flag
    0x01; sandbox only (`Config.AllowProductionInit` default false; production
    is blocked earlier). Store key `ft.init_sent.<CashBoxID>` (since the reviewer fix: `ft.init_sent.<caseHex>.<CashBoxID>`, op id and key carry the case) is set when
    fiskaltrust processed it (200/201 decoded, or 409 only), never on a transport
    error/401/5xx. After a healthy init the SAME sale is re-sent once under
    `retryOperationID(saleID)`; never loops, never replays old sales.
    `ft.queue_state` (`out_of_service|initial_operation_sent|ready`) feeds the
    `queue_state` field of the status answer and the `queue_stopped` warning.
    Re-send skipped past `ResendBudget` (1.3 s). Init moment stored
    (`ft.init_moment.*`) so a replay body is identical. Save + Test (op `test`)
    calls Register once; it is skipped when queue state is `ready`.
- Never import `tsefake`/`providertest`/`fiskaltrust/ftstub` from
  `src/main.go`; `scripts/check-no-fake-provider.sh` (+ its `.test.sh`)
  enforces it.
  Run `go test -tags tsefake ./src/internal/...` too.

## Before committing

- **Any PR that touches a shipped file — `manifest.json`, `README.md`,
  `LICENSE`, `locales/*`, or anything that feeds the WASI module (`src/*`,
  `go.mod`, `go.sum`, `scripts/build.sh`) — must bump `manifest.json`'s
  `version` in the same PR.**
  `scripts/package.sh` bundles `manifest.json`/`README.md`/`LICENSE`/
  `locales/` plus the *compiled* `bin/plugin.wasm` into the release
  artifact; `bin/` is gitignored and can never appear in a diff, so the
  guard keys off everything that produces it — the sources (`src/*`), the
  dependency pins (`go.mod`, `go.sum`) and the build recipe itself
  (`scripts/build.sh`: a new `-ldflags`/`-trimpath`/`-tags` or a different
  `GOOS`/`GOARCH` relinks the binary with `src/` byte-identical).
  `auto-tag-release.yml` only cuts a release when the version
  differs from the last tag; without a bump the change lands on `main` and
  then silently never ships (ut-docs#1940, rolled out to this repo in
  ut-docs#1948). Enforced by `scripts/check-version-bump.sh` (CI job
  `version-bump`, PRs only), with `scripts/check-version-bump.test.sh` as
  its own self-test (run first in the same job). A PR touching only
  `docs/`/`.github/`/`scripts/` other than `build.sh` and `package.sh` (the
  packaging recipe, ut-docs#5147) is exempt. Never
  publish by hand — tag `v<version>`.
- `go test ./...` — now covers `src/datev`, `src/fiskalyparse`,
  `src/fiscalsign`, `src/taxrate`, `src/chargepolicy` and `src/wasmrun` (the last actually
  compiles and runs the plugin as wasm, so it is slower than the rest;
  `src/main.go` remains untestable directly, wasip1-only).
- `bash scripts/build.sh` (the real build check — cross-compiles
  `GOOS=wasip1 GOARCH=wasm`).
- `bash scripts/validate.sh` (manifest shape: `canonical_type: tax`,
  `countries: ["DE"]`, one `tax`-type and one `export`-type entry, and that
  no map/list-typed setting's `default_value` is a JSON-string-wrapped
  object/list instead of a real one — ut-docs#1255/#1270).
- Keep README.md's status table and this file's caveats current — this repo
  exists specifically to be honest about what's real vs. placeholder; don't
  let code changes silently upgrade a claim without re-verifying it.
- Standards & decisions live in the docs repo (`adr/`, ADR-0007
  document-first). Behaviour changes update the README in the same session.

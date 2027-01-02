# Germany Fiscal Compliance (TSE + DSFinV-K + DATEV) — Universal Till plugin

A WASM (`GOOS=wasip1 GOARCH=wasm`) plugin implementing Germany's KassenSichV
fiscal requirements via **fiskaly**'s Cloud-TSE ("SIGN DE") API for
per-transaction TSE signing, and fiskaly's DSFinV-K API for tax-audit
exports. Built per [`ut-docs` ADR-0025](https://github.com/universaltill/ut-docs/blob/main/adr/0025-country-tax-and-fiscal-compliance.md)
("Country-specific tax rates and fiscal compliance"), which chose fiskaly as
the first integration target because SumUp itself delegates TSE signing to
fiskaly rather than building it in-house — real-world precedent that this is
the standard integration shape for German fiscal compliance.

Also builds a **DATEV EXTF Buchungsstapel export** (ut-docs#41) — a
locally-generated accounting-batch file for handing sales to an accountant,
unrelated to fiskaly/KassenSichV (see its own section below).

## Status: starting skeleton, not a certified compliance solution

Read this section before installing on anything that isn't a test till.
Labeled the way `germany-pos-parity-backlog.md` labels claims — "confirmed"
vs. "researched, not tested":

| Claim | Status |
|---|---|
| SIGN DE (TSE signing): host, auth, TSS/client/transaction lifecycle, `standard_v1` receipt schema | **Confirmed 2026-08-18** against a real fiskaly TEST-environment sandbox: auth → create TSS → initialize → create/register a client → start+finish a transaction (19% VAT, card) → retrieved with a valid ECDSA signature. Fixed two real bugs this uncovered: `signDEBase` was pointed at `kassensichv.io`, now confirmed **dead** (plain 404 on every path, not fiskaly's server anymore) — corrected to `kassensichv-middleware.fiskaly.com/api/v2`; `parseSignResponse` was reading the signature from a `tss_tx_result` wrapper that doesn't exist in the real response (it's top-level `signature.value`) — would have silently discarded every real signature even with a working host. See `src/main.go` doc comments for exactly what was and wasn't exercised (e.g. only the `NORMAL` VAT bucket, not `REDUCED_1`/`NULL`/`SPECIAL_RATE_1`; this test's own curl script used a 3-call start/update/finish sequence, while this plugin's code uses a 2-call start/finish sequence — architecturally consistent with fiskaly's revision model but not independently re-verified). |
| DSFinV-K export: endpoint paths/request shapes | **Researched, not tested — unchanged by the 2026-08-18 fix.** Still points at `kassensichv.io` (now confirmed dead), and may need a genuinely different host from SIGN DE's, not just a different path — see `dsfinvkBase`'s doc comment in `src/main.go`. Every endpoint here remains flagged `NEEDS SANDBOX VERIFICATION`. |
| Tested against a real fiskaly sandbox/production account | **Partially done, 2026-08-18.** SIGN DE's raw API contract was exercised directly (see row above). The compiled plugin now runs through a real wazero runtime (see the end-to-end row below) but against a *stubbed* HTTP layer, not live fiskaly — the two halves are each verified, their combination is not. DSFinV-K has not been touched at all. |
| DSFinV-K export format/content is legally compliant | **Not verified, at all.** No DSFinV-K output from this plugin has been checked against the DSFinV-K spec or a real tax audit. |
| KassenSichV compliance overall | **Not certified.** This is a starting skeleton. A merchant must get real legal/tax-advisor sign-off before relying on this for a live business — this plugin existing does not make a till KassenSichV-compliant. |
| `go build ./...` / `scripts/build.sh` | **Confirmed** — builds clean as of this commit (see CI). |
| End-to-end behavior against the till's real event bus | **Partially verified, and now covered by a committed test suite** (`src/wasmrun`, 2026-08-19). The `fiscal.sign.ask` path is exercised against the REAL compiled `plugin.wasm` in a real wazero runtime (same engine `universal-till` uses) with stubbed host functions: event dispatch, settings lookup, the auth→start(`tx_revision=1`)→finish(`tx_revision=2`) call order, the exact money in the signed body, the full §6 evidence (RFC3339 timestamps, not raw epochs), and the exact stdout JSON for the approved path plus failure paths (fiskaly 5xx, unconfigured, malformed payload, unbalanced receipt → `cannot-sign`, a legacy `refuse` business-tip setting now signing proportionally) and the tipped/discounted sales that now sign. Proven to bite: deleting the dispatch, dropping `tax` from the VAT gross, or answering `approved` without a signature each fail it. Still NOT proven: `universal-till`'s actual host-function implementations, a real installed-plugin flow through the till UI, and the HTTP layer here is a stub rather than live fiskaly — the two halves are each verified, their combination is not. |
| `sale_type` ("sale"/"return") reaches signing and selects a distinct `receipt_type` | **Wiring CONFIRMED 2026-09-03** (ut-docs#1404): `fiscalsign.Request.SaleType`/`IsReturn()` are unit-tested (`src/fiscalsign`), and `src/wasmrun`'s `TestFiscalSignAsk_ReturnSignsWithDistinctReceiptType` runs the compiled plugin twice against otherwise-identical payloads differing only in `sale_type`, asserting the two signed bodies use different `receipt_type` values (`RECEIPT` vs `RECEIPT_0104`). This closes the "does core's signal reach the branch at all" gap (it didn't, before this: `signInput.SaleType` existed and `signTransaction` already branched on it, but nothing ever populated it, so the branch was permanently dead). **Two things this does NOT confirm, both flagged `NEEDS SANDBOX VERIFICATION` in `src/main.go`'s doc comment:** whether `RECEIPT_0104` is actually fiskaly's real return-receipt code, and whether fiskaly expects a return's `amounts_per_vat_rate`/`amounts_per_payment_type` as the same positive magnitudes a sale carries (distinguished purely by `receipt_type`, which is what this plugin sends today, matching core's own contract) or as negative amounts — if fiskaly's real schema wants the latter, a return is still recorded as positive turnover today, just correctly labeled `RECEIPT_0104` instead of `RECEIPT`. **Does NOT yet pick the right receipt_type in the sense of "verified correct against fiskaly"** — it picks the receipt_type this plugin's own code has (unverified) decided is right. |
| `charge.policy.ask` answer (ut-docs#974, v0.9.0) | **Wire shape and wiring confirmed; DSFinV-K effect NOT verified.** `src/chargepolicy` unit-tests the exact JSON; `src/wasmrun`'s `TestChargePolicyAsk_AnswersGermanPolicy` runs the compiled plugin and decodes its stdout strictly against a mirror of core's `chargePolicyAskResponse`; `TestManifestSubscribesChargePolicyAsk` pins the hook in `manifest.json`. By inspection of core's `validateChargePolicy` (`internal/pages/charge_hook.go`), `pos.BuildCharges` (`internal/pos/charges.go`) and the tip default in `internal/pages/pos_api.go` — and an uncommitted one-off run of both through core on 2026-09-26 — this answer yields the same charge list and tip default as core's no-plugin default, so no German sale is charged or taxed differently. No committed test in either repo pins that equivalence: if core changes `BuildCharges`, re-check this row. `fiscal_business_case: "TrinkgeldAN"` is an opaque passthrough core stores nowhere today, and this plugin's DSFinV-K export is still the unverified skeleton above, so no real DSFinV-K export has shown this value landing anywhere. |
| DATEV EXTF file structure (31-field header row 1, 125-column header row 2, semicolon-delimited, Windows-1252, CRLF) | **Confirmed against a real reference file** (github.com/ledermann/datev's `EXTF_Buchungsstapel.csv`, byte-verified 2026-08-01), not reconstructed from memory — see `src/datev/datev.go`'s package doc comment. An independent review caught an early draft undercounting header row 1's trailing fields (27 vs. the real 31); fixed and pinned by `TestHeader1_FieldCount`. Unit-tested (`go test ./src/datev/...`), including a Windows-1252 round-trip check on the umlaut/en-dash header text. |
| DATEV format-version numbers (`700`/`21`/`13`) and Soll/Haben booking convention (Kasse debited, Erlöskonto credited via an Automatikkonto, no BU-Schlüssel by default) | **Researched, not confirmed against DATEV's current published spec** (developer.datev.de 403'd when fetched) or a real accountant/DATEV import. Matches the reference file and common SKR03/04 practice, but NEEDS ACCOUNTANT VERIFICATION before a real filing. |
| DATEV chart-of-accounts mapping (which Konto/Gegenkonto number per tax rate) | **Never guessed.** No default real account numbers anywhere in this plugin — `datev_konten_by_method`/`datev_erloeskonten`/`datev_konto_gutschein`/`datev_konto_gutschein_zahlung`/`datev_konto_geldtransit`/`datev_konto_trinkgeld` (and the legacy `datev_konto_kasse`) are merchant/accountant-configured settings; the export refuses (with a clear error) rather than emit an unconfigured, ambiguous or invented account number. |
| §146a Abs. 4 AO notification summary (`paragraph146a-de`, ut-docs#937) | **Local data transformation, no external API — the whole plugin-side field list/order/labels mirror the pilot's incumbent (certified) vendor's own output**, captured in ut-docs#665's 2026-08-14 research comment. `go test ./src/paragraph146a/...`. **Does NOT include ELSTER XML** (the real schema is unverified against BMF/ELSTER docs — deliberately deferred, not guessed, see ut-docs#937's "Explicitly NOT in this card") and **does NOT file anything** — the shop still submits via Mein ELSTER themselves. **Excludes TSE-PIN/TSE-PUK by construction** — the till never stores either (the incumbent's own output was found to leak both in plain text); this is a satisfied non-goal, not a redaction. `Ablaufdatum der TSE` (TSE expiry) is a known gap — the core register doesn't track it yet, see "Known gaps" below. |
| fiskaltrust cloud CashBox adapter (`src/internal/tseprovider/fiskaltrust/`, ut-docs#7296) | **Sandbox run done, no real production call yet: real sandbox calls since 2026-12-06; on 2026-12-10 (v0.16.2) Test connection passed, the queue started and a sale was signed (`docs/code-reviews/2026-12-10-fiskaltrust-real-evidence-types.md`).** Wired in v0.15.0 (WP3): `src/main.go` selects it when core's `fiscal_credential_get` returns a `fiskaltrust` record (sandbox; production since v0.20.0, see the end of this cell), and `fiscal.provider.status.ask` (ops `test`, `recover`) answers the connect screen. CI tests run against the swagger-derived stub (PosSystem API v2 `/echo` + `/sign`, spec pinned by sha256). **Net grant (v0.16.0, ut-docs#7838):** the hosts are in `provider_permissions.fiskaltrust`, never in a plain `net:` line; core counts each only while fiskaltrust is the selected provider in the host's own environment (until v0.19.0 the manifest named the sandbox host only). **Needs core >= 0.37.1** (`min_pos_version` is 0.47.0 since v0.16.6, the till release that charges the takeaway rate): a core before 0.37.1 does not know the field, so its signature check refuses the signed v0.16.0 release and the till keeps the version it has (0.15.0, where Test answers `not_permitted` and sign answers `unreachable`). (The `fiscal_credential_get` import alone needs core >= 0.36.8.) German evidence mapping, ftState flag meanings (and which non-zero flags coexist with a valid signature: the swagger example shows `0x08` on a signed receipt, so a really-signed receipt may be declared unsigned until settled), DE case values, the refund/return shape (sent in the sandbox since v0.18.0, ut-docs#8925, as in the published examples: negative, flagged, with the original receipt when that one is signed) and whether the cloud ever answers a structured 400 content error are **[U] unverified**, except what the 2026-12-10 sandbox run showed: the real signature item types are `0x4445_2000_0000_00NN` (the swagger said `0x4445_2000_0010_00NN`), and a signed sale answers 201 with ftState 0; the evidence data values (counter, times) were checked by length only. **Initial operation (v0.16.1):** a fresh sandbox queue answers every `/sign` with ftState `0x4445000000000001` (out of service, only a `SANDBOX` placeholder signature) until it gets an initial-operation receipt (`ftReceiptCase 0x4445_2000_0000_4001`, empty item arrays; the swagger has no German example; the 2026-12-10 sandbox run accepted it and the queue started). The adapter sends it once, sandbox only: from Save + Test (`fiscal.provider.status.ask` op `test`, answer field `queue_state`) or, when a sale's `/sign` answers exactly the `0x01` flag, once before re-sending that same sale once under a new operation id (the first attempt carried no real signature). Marked in storage per environment, CashBox and receipt case (sandbox: `ft.init_sent.<case>.<id>`) once fiskaltrust processed it (answered 200/201 or 409); a transport error, 401, 422 or 5xx leaves it unmarked and a replay sends the identical body (first moment stored). The re-send is skipped when the init took over 1.3 s (core's 3 s budget): that sale stays unsigned, the queue is healed for the next. The last known queue state and, when out of service, its reason are kept per environment and CashBox (`ft.queue_state.<env>.<id>`, `ft.queue_reason.<env>.<id>`, v0.16.6) and sent as `queue_state` / `queue_reason`. Save + Test skips the init when a sale already signed (queue `ready`); **[U], not yet tried in the sandbox:** whether fiskaltrust accepts or rejects a start receipt on an already-running queue. **Article lines (v0.17.0, ut-docs#8926):** with a core that sends `lines` (contract 1.20.0), `/sign` carries one item per article, discount, voucher, service charge and tip, checked against the signed sums per VAT rate; without lines, or when they do not add up, it carries the sums as before. All codes are compared with fiskaltrust's German tables (`docs/code-reviews/2026-12-27-fiskaltrust-german-codes.md`, pinned by `codes_internal_test.go`) and are **[U]** until a sandbox run. Production never sends the start receipt this way (`AllowProductionInit` is false). Never re-ask a sale whose request never arrived (ADR-0056). No compliance claim (ADR-0040). `go test ./src/internal/tseprovider/fiskaltrust/...`. Since v0.19.0 it also sends the daily closing, cash taken to the safe, payouts and deposit refunds (fiscal.record.ask; fiskaltrust says that it does not process deposit items yet; adjustments, monthly and yearly closings are not sent). **Production (v0.20.0, ut-docs#8921, #8923), open in this plugin, never called yet:** `client.go` holds our PosSystemId. Sent in production: sales, returns, daily closings, cash movements, the zero receipt and the start receipt. Not sent: deposit refunds, the cancellation of a sale that was signed but not stored, late sales, tips that the business keeps, and returns that take back a sold voucher. The record types were read in the sandbox exports of 2026-12-27 (`docs/code-reviews/2026-12-27-production-open-8921.md`). The till decides which shop signs for real: it opens the production host only for a shop that Universal Till switched on (needs core >= 0.47.0). A production queue is started only by op `start`, after the owner confirmed it on the till: it asks the queue first and sends a start receipt only when the queue says that it was not started. **Sandbox only (v0.21.0, ut-docs#9002):** for a cash movement that got no answer the till can ask for the stored one (`ask.go`, flag "receipt request"); it is never signed again. Production answers `not-supported` until ADR-0056 amendment 2 is accepted. |

## What this plugin does

Two canonical-type entries in one manifest, per ADR-0025 (no new plugin type
needed, ADR-0002's `tax`/`export` types already exist):

- **`tax` — TSE signing.** Hooks **`fiscal.sign.ask`** (core's real,
  blocking, tender-phase signing point — `sale.completed` was removed in
  v0.4.0). For each sale,
  attempts a real two-call TSE-sign round-trip against fiskaly's SIGN DE API:
  start the transaction (`state: ACTIVE`), then finish it (`state:
  FINISHED`) with a receipt schema built from the sale's real line items
  (VAT-rate buckets from `tax_rate_bp`) and payments (cash vs. non-cash).
- **`export` — DSFinV-K export.** Calls fiskaly's DSFinV-K API to trigger an
  export for a date range. Reachable from a manager's Data/Export page in
  the till since ut-docs#189 (`export.requested.ask` hook) — see "Known
  gaps" below for what's still incomplete once triggered.
- **`export` — DATEV Buchungsstapel export.** A second `export`-type entry
  (`datev-buchungsstapel-export-de`), also reachable from the Data/Export
  page. Unlike DSFinV-K, this needs no fiskaly account: it's a pure local
  transformation of data the till sends in the `export.requested.ask`
  payload into a DATEV EXTF CSV file, returned inline (`content_b64`) for
  immediate download — see `src/datev/`. Since v0.5.0 (ut-docs#1005) the
  preferred grain is **one posting set per archived day-close (Z-report)**:
  the entry declares the `eod_closes` entity, the host sends every archived
  close in the range, and `datev.BuildFromCloses` emits one row per
  (payment method × VAT rate) cell of that close's own cross-tab — `Konto`
  by payment method, `Gegenkonto` by rate, gross amounts — plus tip
  liability, voucher-issuance liability and cash-skim (credit) rows, all
  keyed to the close's Z-number in Belegfeld 1 with `Festschreibung=1`.
  Because the input is the *already-archived, immutable* Z-report JSON, the
  batch reconciles to the Z-report by construction — it is never re-queried
  from live sales. Routing is on the field's *presence*: a host that
  supports `eod_closes` always sends it (`[]` when the range has no
  archived close, in which case the export refuses with a clear
  "close the day first" error rather than silently switching grain). A
  close whose Z-report shows a non-zero net but whose cross-tab has no
  non-zero cell (e.g. archived before the cross-tab existed) refuses the
  export and is named (`Z<n> (<day>)`), rather than silently dropping out
  of the batch (ut-docs#3421, v0.10.1). A cross-tab that is present but
  only partial is not detected — see Known gap #9. Only
  when the field is entirely absent (a pre-#1005 host that doesn't know
  the concept) does the pre-v0.5.0 per-sale grain (`datev.Build`, one row
  per sale × tax line against `datev_konto_kasse`, ut-docs#221) still
  answer — see `src/main.go`'s routing comment.
- **`export` — §146a Abs. 4 AO notification summary (ut-docs#937, v0.6.0).**
  A third `export`-type entry (`paragraph146a-de`), declaring the
  `fiscal_register_de` entity. Like DATEV, needs no fiskaly account: pure
  local transformation of the host-supplied till/TSE register
  (`internal/data.FiscalRegisterDEStore`, core, #665) into a plain-text
  human-readable summary, grouped by business location (gross method — one
  block per location covering every till/TSE recorded there, never one per
  till), returned inline (`content_b64`) — see `src/paragraph146a/`. Data
  capture only, same as #665: this does not file the notification, the shop
  still submits it via Mein ELSTER themselves.
- **Dine-in/takeaway VAT rate switching (§12 UStG).** Subscribes to
  `tax.rate.ask` — a generic, blocking, value-returning hook
  (`EventBus.Ask`) universal-till's core added specifically so this rule
  didn't have to live in core itself (see `universal-till`'s
  `docs/code-reviews/2026-07-28-tax-rate-plugin-hook-refactor.md`). Core
  asks this plugin "what's the rate for this line, given this order type";
  `handleTaxRateAsk` in `src/main.go` answers from the merchant-configured
  `takeaway_rate_overrides` setting (tax_code_id → basis points) when the
  order type is takeaway, or declines (writes nothing) for dine-in, `"none"`
  (the shop has the dine-in/takeaway choice switched off — the item's own
  rate applies), any other order type, or an unconfigured tax code — core
  then falls back to the line's own rate.

- **Service-charge / tip policy (ADR-0061, ut-docs#974, v0.9.0).**
  Answers core's `charge.policy.ask` (a blocking, whole-store ask) with
  Germany's row from ut-docs#961: a service charge is permitted but has no
  suggested rate (the merchant opts in; the till's own configured rate
  stays authoritative), it is taxed at the underlying supply's own §12 UStG
  rates (`service_charge_tax_basis_bp: 0` — core apportions by net line
  value, so a mixed 7%/19% bill is never flat-taxed), tips default to the
  employee, and the DSFinV-K business case is `TrinkgeldAN`. No additive
  statutory levies are declared (ADR-0062's `charges` list is GCC-only and
  core applies each item verbatim). This matches core's no-plugin default
  exactly, so no sale is charged differently; a tip the business keeps
  (TrinkgeldAG) stays an explicit per-payment choice, handled at signing by
  `tip_business_vat_treatment`. Pure constant, no HTTP, no settings —
  `src/chargepolicy/`. The hook is non-exclusive and core takes the first
  non-empty answer in plugin-id order, so with a second country tax plugin
  also installed only one policy applies, and core logs nothing about the
  collision — install one country plugin per till.

## Localization (ut-docs#1883)

The three `export`-type entries' `label` fields are locale keys
(`tax_de.entry_dsfinvk_export_label`, `tax_de.entry_datev_export_label`,
`tax_de.entry_paragraph146a_export_label`), not literal English text — per `architecture/plugin-architecture.md` §7's
convention, resolved by core's `plugins.Manager.syncLocales()` merging this
plugin's `locales/*.json` into the translator. `locales/en.json` (base) and
`locales/de.json` (German, the live-pilot market) are shipped; `en.json`'s
key set is checked against every other locale file by
`scripts/guard-plugin-i18n.sh` in CI. The `tse-sign-de` (`tax`-type) entry's
label is left as a plain literal — it isn't rendered anywhere in the till UI
today (no template calls `T` on a `tax`-type entry's label), so giving it a
key would be speculative, unverified scope; add one if a real render path
for it appears.

**Known gaps this does NOT close (see ut-docs#1883's own scoping comment,
and its independent review, for the full finding):**
- `ut-plugin-payment-sumup`'s payment-method label ("Card (SumUp)") and
  every plugin's generic settings-field labels (`fiskaly_api_key`,
  `sumup_reader_id`, …) render as raw, untranslated text in core today —
  `web/ui/pages/index.html`'s Pay-tab buttons and
  `web/ui/pages/plugin_settings.html`'s setting `<label>`s never call `T`
  on those fields at all, unlike the export-entry picker this card fixed.
  That's a bigger, cross-cutting core change (payment-method names are
  copied verbatim into the `payment_methods` table at install/sync time,
  not resolved at render time), tracked separately rather than attempted
  here.
- A **plugin `theme`-type entry's label** (`web/ui/pages/settings.html`'s
  theme picker, a few hundred lines from the export picker this card
  fixed) and a **plugin `button`-type entry's label**
  (`web/ui/partials/plugin_buttons.html`) are the same class of
  manifest-supplied string as an `export` entry's, and neither goes
  through `T` either — found in this card's own review, not fixed here
  since no theme/button plugin in the ecosystem ships a key-shaped label
  today (nothing to regress), but worth closing in the same pass as the
  payment-method gap above rather than leaving a third inconsistent spot.

## Known gaps (read before assuming this "just works")

1. **Cloud-TSE vs. offline-first — the *architectural* half is resolved
   (v0.4.0); the *legal* half is not.** This gap previously described
   `sale.completed`'s dead end: non-blocking, fired after the sale, so the
   plugin could not block, reverse or even declare a failure, and worked
   around it with a private "unsigned, pending retry" queue. **That hook
   and that queue are gone.** The plugin answers `fiscal.sign.ask` — a
   blocking, tender-phase point with a 3000 ms budget and a
   `proceed-and-declare` policy — so core provides the journal marker,
   receipt outage notice and operator alert. Core never re-asks for a signature in the background (ADR-0056). A failure
   is now declared and visible, and the sale still never blocks on
   connectivity (ADR-0003 intact).

   What is **still unresolved**, exactly as ADR-0025 flags it: whether a
   sale left permanently unsigned after a declared outage is an acceptable
   treatment under §146a AO (ADR-0044 Decision 5, ADR-0056; open, gate G10
   of ADR-0241). That needs real
   TSE-vendor/legal confirmation and is **not decided by this plugin**. A
   local/hardware TSE (dongle or TSE-integrated printer) may still be the
   right primary target for exactly that reason — ADR-0044 Decision 2 says
   so, and ADR-0055 records that such a backend cannot live in this wasm
   plugin anyway.

2. **DSFinV-K export is now reachable from the till (ut-docs#189), but only
   as a trigger.** A manager's Data/Export page action publishes the
   generic, blocking `export.requested.ask` event
   (`universal-till/internal/pages/data_api.go`); this plugin declares that
   event in `manifest.json`'s `hooks[]` and answers it in `main()`,
   calling `exportDSFinVK` and reporting back whether the fiskaly trigger
   call succeeded. Because `exportDSFinVK` only ever *starts* an async
   fiskaly job (can take up to an hour per fiskaly's docs — see Known gap
   #3), the response never has file bytes to hand back inline; the till
   shows the trigger result as a status message, not a download. Polling
   fiskaly for the finished export and surfacing a real download is not
   implemented.

3. **DSFinV-K export would be incomplete even once wired up.** A real
   DSFinV-K export depends on `cashPointClosing` records — periodic
   aggregates of every signed transaction — existing in the fiskaly account
   before `/export` is triggered. This plugin does **not** build those.
   Calling `exportDSFinVK` today triggers an export against whatever
   (likely empty) closings already exist, not a real export of this till's
   sales. That aggregation step is real, non-trivial work, left undone
   here — whoever builds it should source from core's sales data / the
   `fiscal_tse_signatures` table (ADR-0044), **not** from `tse_result:*`
   plugin storage: since ut-docs#1299 that's a bounded 256-entry sample
   (see Known gap #8), not an exhaustive per-sale log, and aggregating
   from it would silently under-report.

4. **VAT-rate and payment-type bucketing is best-effort.** `fiscalsign.VATRateBucket`
   maps 19%/7% basis-point rates to fiskaly's `NORMAL`/`REDUCED_1` schema
   enum; anything else falls back to `SPECIAL_RATE_1` rather than guessing
   further (fiskaly's enum also has `REDUCED_2`/`NULL`/`SPECIAL_RATE_2-5`).
   `fiscalsign.PaymentTypeBucket` only distinguishes `CASH` vs. `NON_CASH` (case-
   insensitive match on `"cash"`) — good enough for the schema's
   granularity, but not exhaustively tested against every payment method
   string the till can produce.

5. **The voucher-proceeds and skim-destination accounts are dedicated
   settings, not inferred.** `EODReport.VouchersIssued` is a day total with
   NO payment-method breakdown, and the cash skim's destination has the
   same shape — so the Konto the voucher-sale money landed on
   (`datev_konto_gutschein_zahlung`) and the skim's transit/safe Gegenkonto
   (`datev_konto_geldtransit`) are each named directly by their own
   setting. When a close in the range needs one of those rows and its
   setting is empty, `BuildFromCloses` refuses with a clear error — it
   never infers an account from how many payment methods
   `datev_konten_by_method` happens to configure (an earlier draft did, and
   refused whole batches for ordinary cash+card shops the moment a voucher
   was sold). Additionally, the legacy per-sale fallback path
   (`datev.Build`, used only when the host sends no `eod_closes` field at
   all) still posts every sale to the single `datev_konto_kasse`, ignoring
   payment method — that grain is superseded, not fixed.

6. **DATEV format-version numbers and the Soll/Haben booking convention are
   not confirmed against DATEV's current published spec or a live
   accountant/import test** — see the status table above. Don't treat a
   structurally valid file as an automatically correct one.

7. **A sale-level discount can make the per-sale DATEV fallback refuse a
   sale outright.** `internal/data.ExportSaleRow.TaxLines` is built from
   `sale_lines` independently of `sales.total` (universal-till's
   `SalesForExport`), and a sale-level discount isn't currently pushed down
   into `sale_lines` — so a discounted sale's tax-line sum can legitimately
   disagree with its total. Rather than book a Kasse debit that doesn't
   match what the till actually took, `datev.Build` refuses the whole
   export and names the mismatched sale(s). This only bites the legacy
   per-sale fallback path now — the day-close grain (v0.5.0) reads the
   archived Z-report's cross-tab, whose banding math already prorates
   discounts, so a discounted sale no longer blocks the preferred export.

8. **`tse_result:*` plugin storage is a bounded 256-key ring, not a
   per-sale log (ut-docs#1299, fixed).** Before this, `recordResult` keyed
   by `"tse_result:"+sale_id` directly — one new key per sale, forever,
   against core's 1024-key-per-plugin `StorageMaxKeys` cap
   (`internal/data/plugin_repo.go`). A steadily-trading shop exhausted
   that cap within roughly a thousand sales, and the failure was
   confirmed silent to the operator: `storagePut`'s only error handling
   is a `log_write` call, which `internal/plugins/wasm_hostfns.go`'s
   `hostLogWrite` always routes to `logging.L().Infof` on the host side —
   never `Warnf`, so it can never reach the operator-visible Problems ring
   (`internal/logging/logging.go` only surfaces `Warn`+). `recordResult`
   now keys through `src/auditkey.TSEResultKey`, which hashes the sale id
   into one of 256 fixed buckets — total storage from this source is
   capped for the life of the till regardless of sale volume. This is
   safe because `tse_result:*` has zero readers anywhere in this codebase
   today (it exists for "a future report/reconciliation surface" that
   doesn't exist yet) and is **not** the system of record for signing
   results either way — core independently durably records every outcome
   via a different mechanism per branch: an approved sale's evidence
   lands in `fiscal_tse_signatures` (ADR-0044), while a not-signed sale
   gets a permanent audit-journal marker plus a receipt notice and
   operator alert (`declareUnsignedFiscalSale`) — either way, independent
   of anything kept here. (Worth noting: the pre-fix unbounded growth was
   actually slightly worse than "this plugin's own cap" — `plugin_storage`
   counts keys per-plugin, so it would eventually have also blocked
   core's own `fiscal_register:*` writes in the same namespace,
   ADR-0072.) **Residual, NOT fixed here**: no WASM plugin has
   any way to reach the operator-visible Problems ring at all — that's a
   host-function-level gap (`log_write` has no severity parameter, and
   there is no `report_problem`-shaped host function), affecting every
   plugin, not just this one. Tracked as a separate follow-up card rather
   than folded into this one (same reasoning as this card's own non-goal
   on raising `StorageMaxKeys`: bigger blast radius, needs its own design
   pass).

9. **A partial day-close cross-tab is not detected (ut-docs#3421).**
   `BuildFromCloses` refuses a close whose Z-report net (minus vouchers
   issued) is non-zero but whose cross-tab has no non-zero cell. It does
   NOT check that the cells add up to that figure, so a cross-tab that is
   present but incomplete would still export with revenue missing. The
   full identity is not asserted because legacy archives would be falsely
   refused (e.g. a pre-#1008 close whose net holds voucher face value but
   which has no `vouchers_issued` field).

## What's real vs. placeholder

**Real (actual HTTP calls to fiskaly's documented API shape, not stubs):**
- `fiskalyAuth` — `POST /auth` with `api_key`/`api_secret`, caches the
  returned `access_token` in plugin storage, re-authenticates when the
  cache is stale or missing.
- `signTransaction` — the two-call SIGN DE transaction lifecycle (`PUT
  /tss/{tss_id}/tx/{tx_id}?tx_revision=1` then `?tx_revision=2`), building
  a `standard_v1` receipt schema from the sale's real line items/payments.
- `exportDSFinVK` — `POST {dsfinvk_base}/export` with a business-date range
  and format.
- Failure handling — never returns a fabricated signature, and never signs
  a receipt whose VAT side and payment side disagree. On either, it answers
  `unreachable` and core applies proceed-and-declare (journal marker,
  receipt outage notice, operator alert). The plugin's
  own `unsigned_queue` was removed in v0.4.0; nothing retries signing in the
  background (ADR-0056).

**Confirmed 2026-08-18 (SIGN DE only — see the status table above for exactly
what this does and doesn't prove):**
- `signDEBase` (now `src/fiskalyparse.SignDEBase`) — `kassensichv.io`
  (previously assumed current) is confirmed **dead**; the real host is
  `https://kassensichv-middleware.fiskaly.com/api/v2`, verified against a
  live sandbox and cross-checked against fiskaly's own docs
  (workspace.fiskaly.com/api/sign-de/).
- The `standard_v1` schema field names (`amounts_per_vat_rate`,
  `amounts_per_payment_type`) and the `NORMAL`/`NON_CASH` enum values —
  accepted and echoed back correctly by a live sandbox. `REDUCED_1`/`NULL`/
  `SPECIAL_RATE_1` were not individually exercised.
- The `FINISHED`-transaction response envelope
  (`src/fiskalyparse.ParseSignResponse`) — the signature and log timestamp
  are **top-level** fields (`signature.value`, `log.timestamp`), NOT nested
  under a `tss_tx_result` wrapper as an earlier draft of this code
  (incorrectly) assumed; that wrapper does not exist in fiskaly's real
  response and would have silently discarded every real signature even once
  the host was fixed. See `src/fiskalyparse/parse_test.go` — table-tested
  against the real captured response, plus a regression test pinning that
  the old wrapper shape must never parse again.

**Still placeholder / unconfirmed:**
- `dsfinvkBase` (`src/fiskalyparse.DsfinvkBase`) — still points at the
  now-confirmed-dead `kassensichv.io`, deliberately NOT changed by the
  2026-08-18 fix. fiskaly's own SIGN DE reference page documents no separate
  DSFinV-K host, which hints the real one may not be a distinct `dsfinvk.*`
  domain at all (possibly the same middleware host, a different path) — not
  verified either way, don't guess.
- `tx_id` generation (`txID` in `src/main.go`) — fiskaly's docs examples
  all use UUIDs; this derives a deterministic pseudo-UUID from the sale id
  since the till's `sale_id` isn't guaranteed to already be one. Whether
  fiskaly strictly requires a v4 UUID or accepts any unique string is
  unconfirmed. **Known related gap, not yet fixed** (ut-docs#819): because
  `txID` is deterministic, a retry of the *same* sale re-issues
  `tx_revision=1` against a transaction id fiskaly may have already
  partially consumed on the first attempt (e.g. `start` succeeded but
  `finish` failed) — that retry can conflict forever instead of draining.
  The plugin's own retry queue was removed in v0.4.0, but this survives
  unchanged: **core** used to re-ask with `retry: true` against the same
  deterministic `txID`; ADR-0056 now forbids belated signing, so core no longer
  re-asks in the background (stale text corrected 2026-12-04). The fix is to `GET` the transaction on
  `start_failed` and adopt an existing `FINISHED` signature — real 2xx
  evidence, never inferring "400 means it was signed", which would break
  the never-fabricate rule.
- The DSFinV-K `/export` trigger request/response shape — reconstructed
  from fiskaly support docs ("ByBusinessDate"/"ByCreationDate" selection,
  TAR/ZIP format), not confirmed.

Every unconfirmed item above is also flagged `NEEDS SANDBOX VERIFICATION` at
its definition (`src/main.go` or `src/fiskalyparse/parse.go`) — the code
comments are the source of truth if this README drifts.

**Upgrade note (0.3.1 → 0.3.2 or any version that changes `permissions`):**
an already-installed plugin's permission ROWS are inserted once and never
reconciled on upgrade (unlike settings) — a new `net:<host>` permission
added in a later version lands **ungranted** until a manager re-grants it
in the till's plugin UI, even though the manifest now declares it. Every
fiskaly call will fail with a permission denial until that happens. Low
impact today (no real installs of this plugin exist yet), but real for
whoever installs 0.3.2 over an existing 0.3.x.

**This IS the till's real TSE signer, since v0.4.0 (2026-08-19,
ut-docs#818).** The plugin declares **`fiscal.sign.ask`** — `universal-till`
core's actual TSE-signing integration point (blocking, exclusive between
signer plugins, persists evidence, renders it on the receipt, gates
ADR-0048's system-of-record check — see
`ut-docs/reference/contracts/fiscal-sign-ask.md`) — so core now sees a
fiscal signer installed. Before this it declared only `sale.completed`, and
core saw **zero fiscal signers** however well the fiskaly call itself
worked.

`sale.completed` has been **removed**, along with this plugin's own
`unsigned_queue`. Core owns the entire failure surface properly now
(journal marker, receipt outage notice, operator alert; no background re-ask, ADR-0056), so a second private retry loop was redundant — and an
independent review proved it was actively harmful: with both hooks live,
every *successfully signed* sale was immediately re-signed against the same
`tx_id`, which fiskaly rejects because that transaction is already
`FINISHED`. Each such sale then got a false "fiskaly was NOT reached" log,
had its `tse_result:*` audit record overwritten from signed to failed, and
added a permanent queue entry.

**The receipt QR code is fiskaly's own (v0.8.0, ut-docs#2880).** The
approved answer carries fiskaly's `qr_code_data` — the DSFinV-K "V0;…"
receipt QR string from the FINISHED transaction — verbatim as the
`receipt.qr_payload` of `fiscal.sign.ask` contract 1.10.0; core stores it
per sale and renders the QR on the receipt and every reprint from it. When
fiskaly returns no `qr_code_data` (or one over the contract's 1 KiB bound)
the answer carries no `receipt` object and the receipt shows no QR — never a
placeholder. Needs a core that implements contract 1.10.0; an older core
ignores the object and keeps its own provisional QR.

**Tips and whole-bill discounts sign, with a balanced receipt (v0.7.0,
ut-docs#833).** fiskaly renders `standard_v1` into DSFinV-K's
`Beleg^<gross per VAT rate>^<per payment type>`, and those halves must be
equal. `fiscalsign.BuildReceipt` makes them equal using the treatments
researched (with sources) on ut-docs#833:

- **Whole-bill discount** (DSFinV-K `Rabatt`, UStAE 10.3): split across the
  sale's VAT rates in proportion to each rate's **goods** gross — floors,
  each capped at the band's goods (gross inclusive, net exclusive), the
  leftover cents filling the bands from the highest rate down up to their
  caps — the contract's and core's own `pos.VATBandsForSale` convention.
  Since v0.12.2 (contract 1.15.0, ut-docs#4282) the cap stops a near-total
  discount over a tiny-goods top band from signing (or, under v0.12.1,
  refusing) a split that differs from the till's Z report. Since v0.12.1 (contract 1.14.1,
  ut-docs#4240) a single-purpose voucher sold in the same sale is not goods:
  it takes no share and keeps the gross it was issued with, so the signed
  split matches the till's receipt, invoice and Z report. A sale with no
  goods at all falls back to every band's full gross, as core does; a
  discount that would take any band below zero is refused (`cannot-sign`).
- **Service charge**: already inside `vat_breakdown` (core, contract 1.5.0);
  never applied twice. Since v0.13.0 (contract 1.16.0, ut-docs#4300) each
  band's charge part (`service_charge_net`/`service_charge_tax`) is taken
  out before the whole-bill discount is weighted and capped, then added
  back — core splits the discount over the goods before folding the charge
  in, so a sale with both now signs the Z report's exact per-rate split.
  A core that predates 1.16.0 sends no charge part; the discount is then
  weighted by the full band gross as before (the sum still reconciles,
  the split may differ from the Z report by a cent per rate).
- **Tip to the employee** (`TrinkgeldAN`, USt-Schlüssel 5 — not the
  business's turnover): in the 0% `NULL` bucket. This is the default for a
  tip with no `tip_recipient` (a pre-1.9.0 core), matching core's own
  persisted default.
- **Tip the business keeps** (`TrinkgeldAG` — taxable turnover, but DSFinV-K
  fixes no rate): per the `tip_business_vat_treatment` setting —
  `proportional` (default: split across the sale's own *taxable* rates like
  an `Aufschlag`, never into `NULL`), or `standard_rate` (all at 19%).
  The merchant's Steuerberater picks; anything other than an exact
  `standard_rate` — including an unrecognised value or a legacy stored
  `refuse`, which is no longer a treatment (ut-docs ADR-0136, #3309) — is
  read as `proportional`, with no migration needed.
- **Multi-purpose voucher sold** (`Mehrzweckgutschein`, DSFinV-K
  `MehrzweckgutscheinKauf`, USt-Schlüssel 5 — not taxable until it is
  redeemed, §3 Abs. 15 UStG): core sends it in `voucher_issues` (contract
  1.14.0, ut-docs#4232) and in `total`, never in `vat_breakdown`. It is
  signed in the `NULL` bucket, keeps its full face value whatever the sale
  discount, and never weights a business tip (v0.12.0). A **single-purpose
  voucher** (`Einzweckgutschein`) is taxed at issue and already arrives as a
  band in `vat_breakdown`. An unknown purpose or a non-positive amount is
  refused with `cannot-sign`.
- Payments count each tip **once**: since contract 1.11.0 (ut-docs#2571)
  every payment's `amount` includes its tip, so the plugin requires
  `Σamount = total + Σtip` to the cent (ut-docs#2976, v0.11.0) and
  answers `cannot-sign` otherwise. A pre-1.11.0 core (universal-till
  before v0.27.1) that leaves a reader-reported tip outside `amount` has
  that sale refused at the till rather than signed under a guessed
  convention — the payload carries no contract version to tell an older
  core apart.

Anything that still does not reconcile is refused with **`cannot-sign`**
(contract 1.3.0; previously `unreachable`): since ut-docs ADR-0136
(#3309) core refuses that tender at the till — reversing any card payment
already captured, keeping the basket so the cashier can fix the tip,
discount or rate or void the sale (a refund/return still completes and is
declared unsigned) — never an **irreversible** TSE record that misstates
the sale. `NULL` has not yet
been round-tripped through a live fiskaly sandbox (see gap 7 below).

**Ordinary sales — including tax-inclusive German pricing — do sign.** Core
fills `vat_breakdown` differently for each convention (inclusive puts the
*gross* in `net`; exclusive puts the true net there and adds `tax` on top).
The plugin reads the payload's `tax_inclusive` flag (contract 1.2.0) and,
only for an older core that doesn't send it, deduces the convention by
testing which reading reconciles with `total`. Reading inclusive pricing as
exclusive would double-count the tax and refuse to sign every real German
sale.

**Rates without a DSFinV-K bucket are refused.** Only 19% (`NORMAL`), 7%
(`REDUCED_1`), 10.7% (`SPECIAL_RATE_1`), 5.5% (`SPECIAL_RATE_2`) and 0%
(`NULL`) are signed; any other rate (e.g. a mis-set tax code) answers
`cannot-sign` rather than being recorded under a rate it isn't.

**`handleTaxRateAsk` (dine-in/takeaway VAT switching) is real, and is the
one piece of this plugin verified against a real wazero-compiled run** — no
fiskaly dependency, so nothing about it needed a sandbox account. Until
ut-docs#1013, that run was ad-hoc and uncommitted (the harness itself was
never kept, only its result recorded in the status table above) — `go test
./src/wasmrun/...` now COMMITS two cases,
`TestTaxRateAsk_TakeawayOverrideAnswersReducedRate` and
`TestTaxRateAsk_DineInAnswersNothing`, driving the real compiled
`bin/plugin.wasm` through wazero exactly like the `fiscal.sign.ask`
coverage elsewhere in that package. The rule itself — the
takeaway_rate_overrides lookup that produces Germany's (product tax class
x consumption mode) matrix (ut-docs#1013) — is extracted into `src/taxrate`
so it also has direct host-level unit coverage of the full matrix,
independent of the wasm-level check.

## Configure (plugin settings)

- `fiskaly_api_key` / `fiskaly_api_secret` — the merchant's fiskaly API
  credentials (fiskaly dashboard → API keys).
- `fiskaly_tss_id` — the TSS (Technical Security System) id created in the
  merchant's fiskaly account. **Not created by this plugin** — TSS creation
  is a one-time setup step, done via the fiskaly dashboard/API before this
  plugin is installed.
- `fiskaly_client_id` (register-scoped) — the fiskaly "client" id
  representing this specific till/register (fiskaly's model: one client per
  point of sale).
- `fiskaly_cash_register_id` — the DSFinV-K API's cash register id (a
  separate concept from the SIGN DE `client_id`, per fiskaly's docs — some
  fiskaly accounts share one id across both APIs, some don't; verify
  against the merchant's account).
- `dsfinvk_export_format` — `zip` (default) or `tar`.
- `tip_business_vat_treatment` — how a tip the **business** keeps
  (`TrinkgeldAG`) is placed on the TSE-signed receipt: `proportional`
  (default) or `standard_rate`; a legacy `refuse` (or any unrecognised
  value) reads as `proportional` (ut-docs ADR-0136). An employee's tip is always
  `NULL` (not taxable) and needs no setting. See "Tips and whole-bill
  discounts" above; ut-docs#833.
- `takeaway_rate_overrides` — JSON object, tax_code_id → basis points, e.g.
  `{"tax-drink-de": 700}` for a drinks tax code that should be 7% on
  takeaway. Edited as raw JSON — there is no dedicated form for this yet
  (see "What a human still needs to do" below).
- `datev_berater_nr` / `datev_mandant_nr` — the DATEV Beraternummer/
  Mandantennummer for the merchant's accountant (from the accountant, not
  guessable). Required — export refuses without them.
- `datev_sachkontenlaenge` — G/L account number length, digits (default
  `"4"`, the SKR03/04-standard length).
- `datev_wj_beginn` — fiscal year start, `MMDD` (default `"0101"`,
  calendar-year; override for a non-calendar fiscal year).
- `datev_konten_by_method` — JSON object, payment method id → the Konto
  the money landed on, e.g. `{"cash": "1000", "card": "1360"}`. Required
  to cover every payment method that appears in the exported closes —
  export refuses and names the missing method(s) rather than guessing an
  account number. (Superseded `datev_konto_kasse` for the day-close grain
  in v0.5.0; the old key stays *declared in the manifest* and read for the
  legacy per-sale fallback path — the till deletes any stored setting whose
  key the manifest stops declaring, so removing the declaration would
  silently destroy an upgraded install's configured value.)
- `datev_konto_gutschein` — voucher-issuance liability Gegenkonto (e.g.
  SKR03 `1796`). No default; may stay empty until a close in the exported
  range actually issued vouchers, at which point export refuses without it.
- `datev_konto_gutschein_zahlung` — the *debit* Konto for voucher-issuance
  proceeds: where the voucher-sale money landed (e.g. SKR03 `1360`
  Geldtransit if vouchers are card-paid). Needed because the Z-report's
  voucher total carries no payment-method breakdown, so it can't be
  inferred from `datev_konten_by_method`. Same empty-until-needed rule as
  `datev_konto_gutschein`.
- `datev_konto_geldtransit` — the cash skim's destination Gegenkonto (the
  transit/safe account the skimmed cash moves into, e.g. SKR03 `1360`).
  Empty-until-needed: export refuses when a close in range has a skim and
  this is unset.
- `datev_konto_trinkgeld` — tip liability Gegenkonto (e.g. SKR03 `1363`).
  Same empty-until-needed rule as `datev_konto_gutschein`.
- `datev_erloeskonten` — JSON object, tax rate in basis points → Gegenkonto
  (revenue account), e.g. `{"1900": "8400", "700": "8300"}`. Required to
  cover every tax rate that appears in the exported period — export refuses
  and names the missing rate(s) rather than guessing an account number.
- `datev_bu_schluessel` — optional JSON object, tax rate in basis points →
  BU-Schlüssel override, only needed if `datev_erloeskonten`'s accounts are
  NOT already "Automatikkonten" (accounts DATEV auto-splits VAT for) — most
  SKR03/04 standard revenue accounts (e.g. `8400`/`8300`) already are, so
  this is usually left empty.

### SKR03/SKR04 presets (copy-paste starting configurations)

Chart-of-accounts numbers are **merchant/accountant configuration, never
code defaults** in this plugin — these presets are documentation to paste
into the settings above and have the accountant confirm, not values the
plugin ever assumes on its own.

**SKR03** (the numbers in ut-docs#1005's reference batch — standard SKR03
practice, NEEDS ACCOUNTANT VERIFICATION for the specific shop before a real
filing):

```json
datev_erloeskonten:    {"700": "8300", "1900": "8400"}
datev_konten_by_method: {"cash": "1000", "card": "1360"}
datev_konto_gutschein: "1796"
datev_konto_gutschein_zahlung: "1360"
datev_konto_geldtransit: "1360"
datev_konto_trinkgeld: "1363"
```

(`8300` = Erlöse 7 % USt, `8400` = Erlöse 19 % USt, `1000` = Kasse,
`1360` = Geldtransit, `1796`/`1363` = sonstige Verbindlichkeiten used for
voucher/tip liabilities in the reference. `1360` doubles as the
voucher-proceeds debit account and the skim destination in the reference
day — card-paid vouchers and drawer cash both flow through Geldtransit;
adjust either independently if the shop's accountant books them
elsewhere.)

**SKR04**: the equivalent accounts differ (SKR04 renumbers revenue into the
4000s and cash/transit into the 1600s), and this plugin does not publish a
guessed SKR04 table — the mapping varies enough by setup that an unverified
one would be exactly the silently-wrong default this repo refuses to ship.
Ask the shop's Steuerberater for their SKR04 (or custom) equivalents of the
four settings above and paste those instead; the export works identically
with any chart once every method/rate that appears is covered.

## What a human still needs to do before this could ever go live

1. **Get a real fiskaly account** (sandbox first) and run every endpoint in
   `src/main.go` against it — resolve every `NEEDS SANDBOX VERIFICATION`
   comment, fix whatever doesn't match reality.
2. **Legal/tax-advisor review** of the whole approach, not just the export
   format — KassenSichV compliance is a legal question this plugin cannot
   answer by existing.
3. **Resolve the offline-first tension** (Known gaps #1) — decide, with
   real TSE-vendor/legal input, whether cloud-TSE-with-retry is acceptable
   or whether a local/hardware TSE path is required, per ADR-0025's
   explicitly-unresolved open question.
4. **Build the cash-point-closing aggregation** (Known gaps #3) so a
   triggered DSFinV-K export is actually complete, and implement polling +
   a real downloadable result once fiskaly's async export finishes (Known
   gaps #2) — today's `export.requested.ask` response is trigger-only.
5. ~~**Test the TSE/DSFinV-K paths against the real wazero host runtime**~~
   — **done for TSE signing** (2026-08-19, ut-docs#818): `src/wasmrun` is a
   committed wazero suite over the real compiled wasm. **Still open for
   DSFinV-K**, which remains entirely unexercised.
6. ~~**Represent tips and whole-bill discounts on the signed receipt**~~ —
   **done in v0.7.0** (ut-docs#833), from published research rather than a
   ruling; the pilot's Steuerberater confirms the `tip_business_vat_treatment`
   setting (see above).
7. **Verify the remaining VAT buckets against the sandbox.** Only `NORMAL`
   has been exercised live; `REDUCED_1` / `NULL` / `SPECIAL_RATE_1` are
   unit-tested for mapping but never round-tripped through fiskaly.
8. **Build a settings UI for `takeaway_rate_overrides`** — today it's a raw
   JSON text field, no form to pick a tax code from the shop's actual
   catalog and set its takeaway rate. A real merchant can't use this
   feature without either that UI or editing plugin settings by hand.
9. **Get the DATEV export's chart-of-accounts mapping confirmed by the
   merchant's actual accountant** before relying on it for a real filing —
   `datev_konto_kasse`/`datev_erloeskonten` are configuration this plugin
   never guesses, but a wrong number entered by whoever configures it would
   still mis-book real accounting records; a real accountant should
   confirm the values, not just that the fields are filled in.
10. **Confirm the DATEV format-version numbers and Soll/Haben booking
   convention** (`src/datev/datev.go`'s package doc comment) against
   DATEV's current published "Formatbeschreibung: Buchungsstapel" and a
   real DATEV import test — this plugin's file is structurally grounded in
   a real reference export, not verified end-to-end.
11. **Decide whether DATEV export should split Konto by payment method**
   (Known gap #5) instead of posting every sale to one Kasse/Bank account.
12. **Push sale-level discounts down into `sale_lines`** (Known gap #7) so a
    discounted sale's tax-line sum reconciles with its total — until then,
    any period containing a discounted sale can't be DATEV-exported at all.
13. **The §146a export has no ELSTER XML, and no TSE expiry field.**
    ut-docs#937's own scope deliberately defers the real
    `Mitteilungsverfahren nach § 146a Abs. 4 AO` XML upload schema until it's
    confirmed against BMF/ELSTER documentation (or fiskaly's SUBMIT DE
    product turns out to cover this and make hand-built XML moot — see
    ut-docs#665's 2026-08-19 research comment). Separately, the incumbent
    vendor's own output includes `Ablaufdatum der TSE` (a hardware TSE's
    real 3–5 year expiry; a cloud TSE reports a `01.01.9999` no-expiry
    sentinel) — core's register (#665) does not capture this field at all
    yet, so this plugin's summary omits it rather than guess a value.

## Provider interface (internal)

`src/internal/tseprovider` defines the provider-neutral TSE contract of
ADR-0226 Decision 3 (nine operations plus capabilities, five answer kinds)
and `providertest` is the contract suite. `tsefake` is a deterministic fake
for tests: it produces no real signature, is built only with `-tags tsefake`,
is in no release, and cannot be selected. `fiskaltrust/` is the fiskaltrust
cloud CashBox adapter over a test-only swagger-derived stub (`fiskaltrust/ftstub`,
also denied from the release by the guard): wired since v0.15.0, shadow/test
only; sandbox run done, a sale was signed on 2026-12-10 (see the status table). Provider selection: the
record from core's `fiscal_credential_get` (manifest permission
`fiscal:credential`) names `fiskaltrust` -> the adapter; nothing stored (-1) or
refused (-2) -> today's fiskaly client in `src/main.go`, byte-identical and
still not behind this interface (deferred by the ADR-0226 2026-11-29
amendment). The access token lives in memory for one dispatch and is never
logged, stored or answered.
**Start of the sale (since v0.23.0, contract 1.32.0, ut-docs#9086).** When the
till says when each line was entered, fiskaltrust gets it as `Moment` of the
item, and the start it recorded (`0x4445_2000_0000_001F`) goes back to the till
as `tse.action_start`. A time after the payment, more than 31 days before it or
unreadable is left out. So is one on the other side of a change of VAT rates
(`rateChanges` in `moment.go`), because fiskaltrust picks the VAT key by it.
Without these times the request is as before. **Sandbox only:** the run of
2027-01-02 has shown the result with requests made by hand. Production sends no
`Moment` until it was seen through the till (`ProductionMomentsProven`).

**Orders and cleared baskets (since v0.24.0, contract 1.32.0, ut-docs#9086).**
`fiscal.record.ask` takes `order` (`0x4445_2000_0000_3004`, TSE process
`Bestellung-V1`) and `sale_abort` (`0x4445_2040_0000_3004`, `AVBelegabbruch`),
and `order_ask` / `sale_abort_ask` for the stored answer. The content must then be
the same, times included: otherwise fiskaltrust says that it has nothing. A later
record and the sale name the **first** record of the order, because fiskaltrust
makes that reference the group of the export. **Sandbox only:** production
answers `not-supported` and sends nothing until `ProductionOrdersProven` and
`ProductionAbortsProven` are set.

`scripts/check-no-fake-provider.sh` fails the build if the fake or the suite
reaches the release wasm.

## Build

```sh
bash scripts/build.sh   # -> bin/plugin.wasm (GOOS=wasip1 GOARCH=wasm)
```

`go build ./...` from the repo root now builds the host-side packages
(`src/datev`, `src/fiskalyparse`, `src/fiscalsign`, `src/taxrate`, and the
`src/wasmrun` test package) and silently skips `src/main.go`, which is gated
`//go:build wasip1`. It therefore does NOT prove the plugin itself compiles
— the real build check is still `scripts/build.sh`, which cross-compiles for
the actual target. (Before 2026-08-19 this repo had only `src/datev` outside
the build tag and the command printed `go: warning: "./..." matched no
packages`; that is no longer what you will see.)

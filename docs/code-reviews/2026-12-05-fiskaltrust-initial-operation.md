# Review: fiskaltrust initial-operation receipt, v0.16.1 (epic #7812)

Date: 2026-12-05. Branch: `feat/ft-initial-operation`. Dev: Sonnet 5.5; Tester:
separate Sonnet agent (mutation checks); Reviewer: Opus 5.5, separate agent.
Verdict: **approve after fixes**. Germany stays shadow/test only (ADR-0241);
no compliance claim. No test called the real fiskaltrust sandbox.

Pre-flight: manifest change = version bump only (0.16.1), no taxonomy or
permission change. README and CLAUDE.md updated. Locales: three
`tax_de.ft_queue_state.*` keys, en + de (the plugin i18n guard needs equal key
sets). Help topic: n/a (the fiscal-provider page is in core). Review record: this file.

## What shipped

- A sandbox queue that answers `/sign` with ftState global flag exactly `0x01`
  (out of service) gets ONE initial-operation receipt, ftReceiptCase
  `0x4445_2000_0000_4001`, then the current sale is re-sent once if the queue is
  healthy. No loop, no replay of earlier sales (ADR-0056).
- Idempotent: operation id and store key (`ft.init_sent.<case>.<cashBoxID>`) are
  derived from the case and the CashBox id; the init moment is stored so a replay
  sends the same body. Only a processed answer (decoded 200/201, or 409) marks it.
- Never in production: `precheck` refuses production; `AllowProductionInit`
  (default false) is an explicit extra gate.
- `Register()` is the explicit init; Save + Test (`fiscal.provider.status.ask`
  op `test`) calls it once, unless the queue state is already ready.
- Status answer carries `queue_state`; ftstub has out-of-service and
  init-does-not-heal modes.

## Findings

| # | Sev | Finding | Status |
|---|---|---|---|
| 1 | Med-high | Three calls in one dispatch could exceed core's 3 s sign budget; the re-send could be signed by fiskaltrust after core declared the sale unsigned. | Fixed: re-send only within `ResendBudget` 1.3 s; test with advancing clock. |
| 2 | Med | 422 counted as processed; init operation id independent of the case value, so a corrected case could never be retried. | Fixed: only 409 counts; id and key include the case; tests for 409/422/401/500. |
| 3 | Low | Package doc comment broken. | Fixed. |
| 4 | Med | Save + Test could init an already running queue. | Fixed: skipped when state is ready. |
| 7 | Low | Init body moment changed between attempts under one operation id. | Fixed: moment stored. |
| 5 | Med | Core does not read `queue_state` yet (not in the contract); Save + Test still answers ok when the init did not heal the queue. | Accepted here; needs a core card (contract field + UI). |
| 6, 8, 9 | Low | Repeat ask for the same sale has no path (no re-ask exists); queue state is per shop, not per CashBox; re-send reuses cbReceiptReference. | Accepted; 9 is on the sandbox-run list. |

## Verification

Full local gate green: go vet (incl. wasip1, tsefake), go test ./... incl. wasmrun, tsefake tests,
build/validate/package scripts, fake-provider and i18n guards. Tester mutations
(drop init_sent mark, `==0x01` to `&0x01`, gate, retry bound): all now caught
after tests were added. No token in logs, store or results (tested).

## Doubt (unverified until the owner-supervised sandbox run)

The v2 case value `0x4445_2000_0000_4001` comes from fiskaltrust's migration guide
(v2 `0x2000_0000_4001` start-receipt, DE v0 `0x4445_0001_0000_0003`) and the
fiskaltrust devkit enum `InitialOperationReceipt0x4001`; the swagger has no DE
example. Also unverified: a second start receipt on a running queue, and a
duplicate cbReceiptReference on the re-send.

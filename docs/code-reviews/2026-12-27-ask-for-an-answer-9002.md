# Asking for the answer to a cash movement (ut-docs#9002), 0.21.0

- Independent review (2026-12-27): approved with the versions 0.21.0 (46f55cb1) and 0.22.0 (599b7e6a).
- Base: `0a6b554b11c3ca9fc308263a87a706a2bf788e11`. Not merged before till 0.47.0 is out.

## What changed

`fiscal.record.ask` takes the kind `cash_movement_ask` (contract 1.30.0). `AskRecord` sends the receipt of the first request again with the flag `0x80000000`, "receipt request". fiskaltrust then returns the answer it stored and signs nothing.

- Production asks too since 29 December: the owner accepted ADR-0056 amendment 2 after the sandbox test below. It needs the same permission as sending (`AllowProductionRecords`).
- Every ask has a new operation id. Under an old one fiskaltrust repeats an old "not there".
- `not-found` only for a 400 whose detail has "Empty response from Middleware". The API gives no code for it, so this rests on a text. Any other answer is `unreachable`, and the till asks again.
- The state flags of a stored answer say nothing about the queue today, so they are not noted.

## What the sandbox did (27 December 2026)

Asked by a probe with the same request, not yet by this plugin: a movement it had came back with its first receipt number; one it never had gave the 400. The export has no row for the asking.

## Tests

- Unit tests and the `RecordAsk` tests of the compiled add-on, against the stub only.

## Sandbox test of 29 December 2026 (till 0.48.0, add-on 0.22.0 as packed, real sandbox)

- The till was killed 0.6 s after it had sent a payout of 3.11 EUR, before the answer. After the restart it asked by itself and noted `fiscal_cash_movement_recorded`. The stored receipt has the time of the movement (10:25:06), not of the asking (10:25:40).
- The DSFinV-K file of the next closing has this movement exactly once, with its signature. The asking left no row.
- A movement that never arrived gave `not-found`; it stays open for the second question 15 minutes later.

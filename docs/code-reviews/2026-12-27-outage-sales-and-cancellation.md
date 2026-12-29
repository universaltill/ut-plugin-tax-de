# Outage sales as failed receipts, and cancelling a signed sale (ut-docs#8925)

**Independent review (2026-12-27): approved with the versions 0.21.0 (46f55cb1) and 0.22.0 (599b7e6a).**

ADR-0056 and ADR-0044, amendments of 2026-12-27, both **Proposed**. In production the plugin answers `not-supported` and sends nothing.

## What changed

- `fiscal.record.ask` takes `late_sale` and `sale_cancel` with the sale as it was asked for signing (contract 1.29.0).
- `late_sale` sends the same receipt with the "failed receipt" flag, under the operation id of the sale. fiskaltrust answers 409 when it already has the sale; the plugin then says `already-known`.
- `sale_cancel` sends every position and payment turned around, with the void flag and the reference to the first receipt. It is `recorded` only with a TSE signature.
- A sale that is signed while the queue is in the state of failed receipts counts as signed. Before, it was declared unsigned although it had a signature.
- HTTP 422 is no longer read as "id already used".

## Seen in the sandbox on 27 December

- Signed, then sent late under the same id: 409. Sent late twice: 200 with the first answer. Sent late, then as a normal sale: 409.
- The state ends with a zero receipt.

Not known: how long fiskaltrust remembers an operation id.

## Risks

- The owner decided on 2026-12-14 that outages are not reported. So the till does not send `late_sale`, and no shop can turn it on.
- The cancellation is built from the first request with the tip setting of the moment. If that setting changes in between, it differs from what was signed. To solve before it opens for production.
- Both kinds have met the sandbox by hand-made requests only, not through the add-on.

## Tests

`after_test.go`, `TestFiskaltrustRecordAsk_EarlierSale` (compiled add-on against a stand-in), `TestBuildSale_ReturnOfANegativeLine`.

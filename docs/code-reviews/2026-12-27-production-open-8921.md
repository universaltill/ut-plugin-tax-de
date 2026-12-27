# The plugin can sign in production (ut-docs#8921)

**Independent review: pending.**

Not merged before till 0.47.0 is out. No request to a production address was made, by hand or by a test.

## What opens in production

| Kind | Proof in the sandbox exports of 27 December |
|---|---|
| Sales | closings 1 to 6: 19 % and 7 %, discount, tip to staff, voucher sold and redeemed, card, cash |
| Returns | closings 1 to 4: whole and part, discounted, reference to the first receipt |
| Daily closing | six closings |
| Cash movements: skim, float, difference, payout | closing 1: Geldtransit, DifferenzSollIst, Auszahlung |

Test, zero receipt and start receipt use the production address too. The start receipt goes out only with op `start`.

## What stays closed, each with a test that nothing is sent

- Deposit refund: `TestWP3_FiskaltrustRecordAsk`.
- `sale_cancel` and `late_sale`: `TestFiskaltrustRecordAsk_EarlierSale`.
- A return with a voucher line: `TestBuildSale_NoVoucherReturnInProduction`.

## Who signs for real

The plugin does not decide it. The till opens the production host only with the live account and the shop's switch `de_fiscal_production`, which is off by default (ADR-0226 amendment). An older till does not take this version: `min_pos_version` is 0.47.0.

## Known and accepted

- When a discounted article comes back, the export calls the discount a surcharge (Aufschlag). Amount, VAT, payment, signature and reference are right. The till cannot influence the label with this shape; a question for fiskaltrust.
- STNR and USTID are empty in the exports of the test account. They come from the portal. A fixed go-live step checks the first production export.
- The first real answer of production is unknown until the owner's first live test.

## Tests

Red before the change: `TestLive_OurPosSystemIDPerEnvironment`, `TestLive_WhatIsOpenInProduction`, `TestFiskaltrustProductionSigns`, `TestWP3_FiskaltrustRecordAsk`, `TestStatusAsk_Start`. `TestProductionEnvironment_NothingSent` is now `TestUnknownEnvironment_NothingSent`; production is covered by the tests above. All against stand-ins; `TestFiskaltrustProductionSigns` runs the compiled add-on.

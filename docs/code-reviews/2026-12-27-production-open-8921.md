# The plugin can sign in production (ut-docs#8921)

**Independent review (2026-12-27): 0a6b554b approved**, to merge only once till 0.47.0 is out (released 2026-12-28). The reviewer ran the tests and compared two sandbox closings with the receipts.

No request to a production address was made, by hand or by a test.

## What opens in production

| Kind | Proof in the sandbox exports of 27 December |
|---|---|
| Sales | closings 1 to 6: 19 % and 7 %, discount, tip to staff, voucher sold and redeemed, card, cash |
| Sales, other kinds | closing 8: 0 % (key 6), 5.5 % (key 4), 10.7 % (key 3), goods by weight (0.235 kg), single-purpose voucher (EinzweckgutscheinKauf at 19 %), service charge (Umsatz at the rates of the goods) |
| Returns | closings 3 and 4: whole and part, discounted, reference to the first receipt. Closings 1 and 2 were made with older code; closing 1 showed the wrong sum that was then corrected |
| Returns, other kinds | closing 8: goods by weight, with service charge, paid to a voucher (MehrzweckgutscheinKauf) |
| Daily closing | eight closings; closing 7 was repeated by the till after an outage and shows the time of the first try as its start |
| Cash movements: skim, float, difference, payout | closing 1: Geldtransit, DifferenzSollIst, Auszahlung |

Test, zero receipt and start receipt use the production address too. The start receipt goes out only with op `start`.

## What stays closed, each with a test that nothing is sent

- Deposit refund: `TestWP3_FiskaltrustRecordAsk`.
- `sale_cancel` and `late_sale`: `TestFiskaltrustRecordAsk_EarlierSale`.
- A tip that the business keeps: `TestFiskaltrustBusinessTipStaysInTheSandbox`. The till cannot make one with this add-on: a tender sent with `business` was stored as `employee`.
- A return that takes back the sale of a voucher, in the sandbox too: `TestFiskaltrustNoReturnOfASoldVoucher`.

## Who signs for real

The plugin does not decide it. The till opens the production host only with the live account and the shop's switch `de_fiscal_production`, which is off by default (ADR-0226 amendment). An older till does not take this version: `min_pos_version` is 0.47.0.

## Known and accepted

- A closing takes 8.5 to 9 seconds in the sandbox. The till waits 10 seconds. Once the answer came too late: fiskaltrust had recorded the closing, the till had not noted it. The till asks again after 15 minutes with the same id, so nothing is recorded twice.
- When a discounted article comes back, the export calls the discount a surcharge (Aufschlag). Amount, VAT, payment, signature and reference are right. The till cannot influence the label with this shape; a question for fiskaltrust.
- STNR and USTID are empty in the exports of the test account. They come from the portal. A fixed go-live step checks the first production export.
- The first real answer of production is unknown until the owner's first live test.

## Tests

Red before the follow-up: `TestFiskaltrustNoReturnOfASoldVoucher`, `TestFiskaltrustBusinessTipStaysInTheSandbox`. Red before the change: `TestLive_OurPosSystemIDPerEnvironment`, `TestLive_WhatIsOpenInProduction`, `TestFiskaltrustProductionSigns`, `TestWP3_FiskaltrustRecordAsk`, `TestStatusAsk_Start`. `TestProductionEnvironment_NothingSent` is now `TestUnknownEnvironment_NothingSent`; production is covered by the tests above. All against stand-ins; `TestFiskaltrustProductionSigns` runs the compiled add-on.

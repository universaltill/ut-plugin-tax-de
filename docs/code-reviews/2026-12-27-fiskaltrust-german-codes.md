# Every fiskaltrust code we send, compared with the published German tables (ut-docs#8926, #8927)

**Independent review (2026-12-27): approved with the versions 0.21.0 (46f55cb1) and 0.22.0 (599b7e6a).** Two wrong codes were found by chance on 2026-12-26, so all codes were compared once, line by line. `src/internal/tseprovider/fiskaltrust/codes_internal_test.go` pins them.

Pages, read on 2026-12-26:
- R: [Type of Receipt, Germany](https://docs.fiskaltrust.eu/docs/poscreators/middleware-doc/germany/reference-tables/ftreceiptcase)
- I: [Type of Service, Germany](https://docs.fiskaltrust.eu/docs/poscreators/middleware-doc/germany/reference-tables/ftchargeitemcase)
- P: [Type of Payment, Germany](https://docs.fiskaltrust.eu/docs/poscreators/middleware-doc/germany/reference-tables/ftpayitemcase)
- K: [Cash Drawer Movements, Germany](https://docs.fiskaltrust.eu/docs/poscreators/middleware-doc/germany/cash-register-integration/cash-drawer-movements)
- G: [General reference tables](https://docs.fiskaltrust.eu/docs/poscreators/middleware-doc/general/reference-tables)

All values stand on `0x4445_2000_0000_0000`. V is the VAT digit.

| What we send | Code | Published meaning in Germany | Page | Result |
|---|---|---|---|---|
| Sale | `0001` | Point-of-sale receipt, Kassenbeleg-V1 | R | ok |
| Return | `0001`, negative amounts, item flag `0002_0000`, whole return also receipt flag `0100_0000` | the flags have no effect in Germany, "Refunds are expressed through negative amounts" | R, I | ok |
| Cash transfer, payout | `0002` | Cash deposit, pay-in, pay-out | R | ok |
| Zero receipt | `2000` | Zero receipt, ends late signing mode | R | ok |
| Day end | `2011` | Daily closing | R | ok |
| Start receipt | `4001` | Initial operation receipt | R | ok |
| Late signing | `0001_0000` | Failed receipt | R | never sent (ADR-0056) |
| Article | `0V` | Unknown type of service | I | ok; the till does not know goods from service |
| Article to take away | `0020_000V` | "not in-house consumption" | I | **was missing**, now sent when the till says it |
| Discount | `0004_000V`, negative | Discount, exported as Rabatt | I, G | ok; see open points |
| Service charge | `2V` | Other services | I | ok |
| Tip kept by the business | `3V` | Tip to owner | I | ok |
| Tip for staff | `38` | Tip to employee | I | ok with lines; **was `07` without lines**, now `08` |
| Single-purpose voucher sold | `4V` | Single-purpose voucher | I | ok |
| Gift voucher sold | `48` | Multi-purpose voucher | I | ok with lines; **was `07` without lines**, now `08` |
| Cash to bank or safe | `2091_0000_00A8` | Geldtransit | K | ok |
| Payout | `00A8`, negative | Auszahlung | K | ok |
| Deposit refund | `0012_000V` | PfandRueckzahlung, "Support is pending" | I | sandbox only |
| VAT 19 % | V = 3 | Normal rate | I | ok |
| VAT 7 % | V = 1 | Reduced rate | I | ok |
| VAT 10.7 % | V = 4 | Average rate, no. 3 | I | **was 2** |
| VAT 5.5 % | V = 5 | Average rate, no. 1 | I | **was 4** |
| 0 %, exempt | V = 7 | Tax-exempt | I | ok |
| Not taxable | V = 8 | Not taxable | I | ok |
| Cash | `01` | Bar | P | ok |
| Card or other cashless payment | `0B` | Other bank transfer, exported as Unbar | P | **was `02`**, exported as Guthabenkarte |
| Voucher as payment | `06` | Voucher, exported as MehrzweckgutscheinEinloesung | P, legacy table | **was `02`** |

## Decisions
- `0B` for cards: the till does not say whether a card was debit or credit. DSFinV-K 3.0.1, "Zahlart Unbar", allows Unbar for a till that cannot tell cashless payments apart. fiskaltrust has no better code for that case; its general "NonCash" is a stored-value card in Germany.
- `06` for every voucher that pays: payment method `voucher` takes only multi-purpose vouchers. Method `gift` (Gift Card, not tracked by the till) is sent as `06` too.
- Tips for staff and gift vouchers without lines share one item, "Not taxable".

## Fields that the export needs
[DSFinV-K Generation, Germany](https://docs.fiskaltrust.cloud/docs/poscreators/middleware-doc/germany/dsfinv-k), Table 1, read on 2026-12-27, lists what the till must send.

| Field | Request | State |
|---|---|---|
| ART_NR, GTIN, MENGE | ProductNumber, ProductBarcode, Quantity | sent |
| WARENGR | ProductGroup | sent from contract 1.25.0; empty for an article without a category |
| EINHEIT, FAKTOR | Unit ("Stück" or "kg"), UnitQuantity 1 | sent from contract 1.25.0 |
| STK_BR | UnitPrice, gross | sent when the shop's prices include VAT |
| INHAUS | takeaway flag | sent |
| BEDIENER_NAME | cbUser | a stable cashier number from contract 1.26.0, never the name, until the legal read has decided |
| KUNDE_* ("if available") | cbCustomer | not sent; the same question for the legal read |
| Daily closing | receipt 0x2011 | sent; "Without the daily-closing-receipts the DSFinV-K export will be empty" |

## Open, for the sandbox run
- fiskaltrust wants a discount directly after its position. A discount on the whole sale is sent as one item per VAT rate at the end, because it does not belong to one position.
- A deposit refund: does a negative amount with both flags (refund and returnable) really become PfandRueckzahlung? The general page says that the refund flag inverts the sign.
- A voucher as payment, alone and mixed, and a return paid back to a voucher.
- Every case is checked in the DSFinV-K export, not only in the answer.
- A returned voucher sale has a negative amount, which the table reads as a redemption.
- On a return the discount is positive with the refund flag. In Germany that flag has no effect, so it may be exported as an extra charge.
- An order with mixed eat-in and takeaway items is sent item by item. A core before contract 1.24.0 does not say it, and then no takeaway flag is sent.
- Nothing of this table has run against fiskaltrust yet. A code can be published correctly and still be refused.

## Tests
Seen failing first, then passing: the table (voucher payment, takeaway), a sale paid with voucher, card and cash, a voucher alone, a takeaway article with discount, sums without lines with tip, gift voucher and an exempt sale. The mandatory export fields: with a group, weighed, a discount, prices without VAT.

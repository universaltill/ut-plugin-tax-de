# 0.24.0: orders and cleared baskets for fiskaltrust (ut-docs#9086)

- Source: the sandbox run of 2027-01-02. Order, negative order, cleared basket, the reference to the first record, an unknown reference and the stored answer were all sent by hand and read back from the export.
- Differs from fiskaltrust's documents as we read them: in the export an order has the type `AVSonstige`, not `AVBestellung`; the group is the text of the named reference, so a chain would split an order.
- Tests first. Seven changes that break the rules on purpose are each caught by a test.
- One line of an order is one item at its final amount. A discount is not an item of its own, and the unit price is then left out.
- Production: `not-supported`, no request, for each kind until its own proof. The sale names no order there either.
- An old till sends none of this, and the request of a sale is unchanged without `order_record_id`.
- Known: when an update opens `Moment` in production while an answer is still open, the question no longer equals what was sent, and fiskaltrust may answer that it has nothing.

Independent review, 2 January 2027, of `2f04e1cad`: ship. The same day the till and this version were tried together with the sandbox: start time, order, cancelled order, cleared basket, a lost answer that was asked again, and the day closing. Production was not tried.

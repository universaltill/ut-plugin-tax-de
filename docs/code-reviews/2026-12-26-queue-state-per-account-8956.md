# The fiskaltrust queue state belongs to one account (v0.16.6, ut-docs#8956, #8606)

Independent review: pending.

## What changed
- `ft.queue_state` was one value for all accounts. It is now stored per environment and CashBox id. The old value is no longer read, so it counts for no account. A sandbox "ready" can no longer make the plugin skip the start receipt of another account.
- A start receipt that fails (refused, server error, no connection) now leaves the state `out_of_service` with a reason code, and the connection test sends it as `queue_reason` (contract `fiscal-sign-ask` 1.19.0). Before, nothing was stored and the test read as a plain success. A later accepted start receipt or a signed sale clears it.

- `min_pos_version` is 0.47.0, the till release that charges the takeaway rate of a tax code. This version is published only after that release.
- The note "start receipt sent" is kept per environment too. The sandbox keeps its key name, so tills lose nothing.

What is sent to fiskaltrust for a sale does not change. Production stays closed: no request, no start receipt.

## Risks
- After the update a sandbox till reads "unknown" until its next signed sale or test. If its queue was started outside the till (in the portal), the next **Test connection** sends one start receipt to a running queue. What fiskaltrust answers to that is not verified. It can happen only in the sandbox.
- Not changed: the failed-mode note is still one value for all accounts. A new account can look failed until Recover is pressed; that stops the self-test, never helps it.

## Tests
- Red first: other account, other environment, old value, and three kinds of failed start receipt.
- Run: the `tseprovider` packages (also with `-tags tsefake`), the fiskaltrust and status tests in `wasmrun`, `validate.sh`, the no-fake-provider and i18n guards. `go test ./...` was not run in full; CI does that.
- Everything against a stub. No call to fiskaltrust was made.

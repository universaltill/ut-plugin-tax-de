# ut-plugin-tax-de rules

## Where to look
- Manifest and release notes → `manifest.json`, `README.md`
- Fiscal signing → `src/fiscalsign/`, `src/main.go`
- DATEV/DSFinV-K/§146a exports → `src/datev/`, `src/main.go`, `src/paragraph146a/`
- Provider adapter → `src/internal/tseprovider/`, `fiskaltrust/`
- Build and validation → `scripts/build.sh`, `scripts/validate.sh`
- Prior detail/reference → `docs/claude-md-reference.md`

## Safety and tax rules
- Never fabricate a TSE signature. Answer approved only after a real successful response containing a real signature.
- Never sign a receipt whose VAT and payment halves do not reconcile. Refuse with `cannot-sign`; TSE signatures are irreversible. Research tax treatment before adding it.
- Only map fiskaltrust `/sign` content errors to `cannot-sign` when structured validation paths identify ChargeItems/PayItems; other errors stay unreachable.
- Read `tax_inclusive`; for older payloads infer only from reconciliation against total. Inclusive `net` may already be gross; never assume `net + tax`.
- Do not re-add `sale.completed` for signing or a plugin-owned unsigned retry queue. Core owns failure declaration and retry; signing is through `fiscal.sign.ask`.
- Never block a sale on connectivity; core must declare and surface signing failure and own any retry.
- Do not treat DSFinV-K as verified until a real sandbox verification proves it. Keep README status and code caveats aligned; never claim unverified behavior is live.
- Keep `datev_konto_kasse` declared in `manifest.json` even if superseded; host upgrade deletes stored values for undeclared settings.
- Never hardcode real chart-of-accounts numbers; refuse when a tax rate lacks a configured account. §146a output must never contain TSE PIN/PUK fields.
- Fiskaltrust token is secret: only `x-cashbox-accesstoken` request header; never logs, reasons, storage, evidence, or response. Production sends only what the sandbox has proven (`ProductionRecordsProven`, `AllowProductionInit`).
- Never sign late or re-ask a sale already declared unsigned. Only a cash movement without an answer may be asked for again (ADR-0056 amendment 2): it returns the stored answer and signs nothing. A retry must send the identical receipt body and operation identity. Never fabricate a recovery signature.
- Keep provider sandbox permissions scoped to the selected provider and sandbox host. Never add broad/plain `net:` grants.
- Never turn an undocumented API fact into an assumption; resolve `[U]` items in an owner-supervised sandbox run before wiring behavior.
- Never import `tsefake`, `providertest`, or `fiskaltrust/ftstub` from `src/main.go`.
- Keep tests and docs honest about what has and has not been verified.

## CI and release rules
- Fake-provider imports → `scripts/check-no-fake-provider.sh`
- Shipped-file version bump → `scripts/check-version-bump.sh`
- Before release → `go test ./...`, `go test -tags tsefake ./src/internal/...`, `bash scripts/build.sh`, `bash scripts/validate.sh`
- Standards and decisions → `ut-docs/adr/`; accepted ADRs bind until superseded. Update README for behavior changes.

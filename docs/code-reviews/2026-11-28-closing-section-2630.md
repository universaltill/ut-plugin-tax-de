# Review record: tax-de closing section (ut-docs#2630 offboarding, fiscal piece)

Date: 2026-11-28. Reviewer: combined Tester+Reviewer subagent (Opus), not the author.

## What shipped
Stilllegung / Außerbetriebnahme block in the §146a summary; describes and supplies data only.

## Findings
- HIGH my-shop checklist keys missing from ut-cloud en-GB.json (guard-cloud-keys): fixed in ut-cloud branch (en-GB/en-US + shrink-only parity allowlist, called out here as a reviewed exception until Weblate).
- MEDIUM (legal): "10 years" retention statement; since BEG IV Buchungsbelege are 8 years. Kept at the owner's brief and ADR-0040; flagged review:legal.
- LOW: checklist keyed on fiscal_records (Germany only today); activated_at written whatever the flag (nullable, additive); logout deferred on caller ctx; empty-string decommissioned_on treated differently by in-use count. Accepted, listed in results/fiscal.md.

## Verification
Narrow tests pass; new tests were seen failing with the production change reverted. Pre-flight: no file writes, no real shop names, no secrets.

## Verdict
Approve for orchestrator integration; legal text is DRAFT until the legal pass.

## Ship review (fresh Tester + Reviewer subagents, ut-docs#2630)
Pre-flight: gate run (vet wasip1, gofmt, go test ./..., build, validate, i18n guard, package, version-bump self-test) = GATE-OK.
- Tester: PASS (new test fails with production change reverted; vet + tests clean).
- Reviewer (Fable): approve with fixes.
  - F1 empty `decommissioned_on`: FIXED. One `isDecommissioned` helper drives both the in-use count and the closing block; test `TestBuild_EmptyDecommissionedOnIsNotDecommissioned`.
  - F2 flat "10 Jahre" wording (no § 147 AO reference; Buchungsbelege 8 years): OPEN, stays DRAFT review:legal; the legal pass must change the text and the test pinning it. ADR-0040's 10 years is a product floor, not a jurisdiction claim.
  - F3 future-dated closing shown in past tense: OPEN, low-medium, wording pass.
  - Low: no Betriebsstätte/register name in closing entries; "Mein ELSTER" reads as the only channel; banned-wording test ignores Build error; no README line.

# Review record: DATEV booking text marks unsigned sales; README corrections (ut-docs#7874, epic #7812)

Date: 2026-12-04. Version 0.15.1. Scope: `src/datev` (a sale the core marks `not_signed` gets " - nicht signiert" in the booking text), README corrections (no background re-asking of unsigned sales, ADR-0056; known gap 1 reworded). Germany stays shadow/test; no compliance claim.

Pre-flight: no new permissions, no network, no secrets; additive JSON field read with a zero default, so an older core that omits it behaves as before.

Review: combined Tester + Reviewer (fresh subagents, Opus reviewer) over the core and plugin changes in three rounds: tester-report-de.md / -2.md, reviewer-report-de.md / -2 / -3 in the run folder; plugin gate (vet, test, tsefake tests, guard-plugin-i18n, check-no-fake-provider, validate) PASS. Finding noted by the Reviewer: on a current core the entry that builds DATEV declares `eod_closes`, so the per-sale path is reached only by older cores; the test comment says so. Verdict: fine to merge; the marker's real consumers are future export entries.

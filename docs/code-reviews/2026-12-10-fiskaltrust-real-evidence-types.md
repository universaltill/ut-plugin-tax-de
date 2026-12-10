# fiskaltrust: read the real evidence types (v0.16.2)

## What shipped
- First real sandbox run (cashbox with a Swissbit Cloud TSE V2, 2026-12-10): fiskaltrust signed the sale (201, ftState 0, 20 signature items) but the plugin refused the answer as `ft_evidence_missing`. The real evidence types are `0x4445_2000_0000_00NN`; the swagger-derived constants used `0x4445_2000_0010_00NN`. Both spellings now read as the same field (`normSigType`); constants follow the real answer.
- `EvidenceShape` + `logShape`: a refused 200/201 logs its structure (state, country, id/ref checks, item types, formats, lengths), never a body, id, reference or data.
- Stable init operation id (uuidV5 of case, cashbox, moment): a retried init no longer answers 409 with a fresh random id.

## Verification
- TDD: `TestParseEvidence_RealSandboxTypeSpelling` failed (evidence refused) before the fix, passes after; `TestEvidenceShape_*` pin that no data is printed.
- `go vet`, `go test ./...` (incl. wasmrun) and `-tags tsefake ./internal/...` pass.
- Driven on the Mac debug till against the sandbox: Test connection ok, queue started, sale signed (`op=finish kind=ok`, 2026-12-10 19:02:39Z).

## Findings
- Accepted: a first sign call after a restart can exceed core's budget and is declared unsigned (by design, ADR-0056); not changed here.
- Unverified: the evidence DATA values (counter, times) were read by length only; the receipt shows them.

Pre-flight: no manifest permission change, no new net host, token never logged.

# Review: README fiskaltrust sandbox status (v0.16.4), 2026-12-21

Epic ut-docs#7812. README and comments only; no behaviour change. Version bump because README.md
is bundled into the package (scripts/check-version-bump.sh).

## What changes
- The status table said "sandbox not yet run". The 2026-12-10 run (record
  `2026-12-10-fiskaltrust-real-evidence-types.md`) passed Test connection, started the queue and
  signed a sale with v0.16.2. The row now says so, names what that run settled (signature item
  types, 201 with ftState 0, the start receipt) and keeps every other item [U].
- Comments in `src/fiscaltrust.go` cite contract 1.19.0 and no longer name locale keys that do
  not exist.

## Independent review (Fable, 2026-12-21)
- README contradicted itself ("stub only" beside "sandbox run done"; "[U], to verify in the
  sandbox" after the run): fixed.
- Stale comments: fixed.
- Plugin gap found (start receipt failing with an HTTP/transport error leaves `queue_state`
  unset): filed as ut-docs#8606, not in this change.

## Checks
go vet (wasip1 and tsefake), gofmt, go test ./... and -tags tsefake, build, no-fake-provider
guard, validate, i18n guard, package dry run, version-bump guard: pass locally.

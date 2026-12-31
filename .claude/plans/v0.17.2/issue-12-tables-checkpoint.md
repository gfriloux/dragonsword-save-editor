# v0.17.2 — fix: `Tables` filter and `checkpoint` error

> One chantier of the next patch release (see also `plan.md`, issue #5).
> This plan bumps no version and does not touch `CHANGELOG.md`.

## Plan: list every user table, report a failed checkpoint

**Type:** bug (issue #12, low severity)
**Objective:** `Tables` hides SQLite's internal tables and nothing else; `Save`
stops when the checkpoint statement fails.
**Why:** two defects found while writing the tests of #9.

1. `Tables()` filters with `name NOT LIKE 'sqlite_%'`. In `LIKE`, `_` matches
   any single character, so a user table named `sqlitex` is hidden. SQLite
   reserves the prefix `sqlite_`, underscore included.
2. `checkpoint()` discards the error of its statement and always returns nil,
   so the `if err != nil { return err }` in `Save` is dead code.

**Layer(s):** `save`.

## Phase 0 (2026-12-31)

- Base: `main` at `9b521f5`, working tree clean.
- `nix develop --command just ci`: green.
- Both points reproduced by the regression tests of step 2.

## Scope

- **In**: the `Tables` query in `internal/save/query.go`, `checkpoint` in
  `internal/save/save.go`, and tests.
- **Out**: reading the `busy` column that `PRAGMA wal_checkpoint` returns (the
  temp database is opened in rollback-journal mode, where there is nothing to
  checkpoint).

## Technical decisions

1. **Escape the underscore**: `name NOT LIKE 'sqlite\_%' ESCAPE '\'`. `LIKE`
   stays, because it ignores ASCII case like SQLite's own reservation of the
   prefix does.
2. **`checkpoint` returns the error of its statement** rather than losing its
   return value. In rollback-journal mode `PRAGMA wal_checkpoint` succeeds (the
   existing round-trip tests go through it), so an error means the database
   handle itself is unusable, and `Save` must not go on to back up and
   overwrite the save from a temp file it could not flush. This is the choice
   that fits invariant 3 of `DESIGN.md` (never corrupt a save).

### Files touched
- [ ] `internal/save/query.go`, `internal/save/save.go`
- [ ] `internal/save/query_test.go`, `internal/save/save_test.go`

### Atomic steps
#### Step 1: plan
**Commit:** `docs(plans): plan the Tables filter and checkpoint error fix`
#### Step 2: failing regression tests
**Verification:** `go test ./internal/save/` fails on the new tests only.
**Commit:** `test(save): reproduce Tables hiding sqlitex and Save ignoring a failed checkpoint`
#### Step 3: fix
**Verification:** `nix develop --command just ci`
**Commit:** `fix(save): list tables named sqlite* and report a failed checkpoint`

### Quality gates
- [ ] `just ci` passes
- [ ] Atomic commits on a dedicated branch

# v0.17.2 — fix: `UpdateCell` must change one row or nothing

> Second chantier of the next patch release (the first is `plan.md`, issue #5).
> This plan bumps no version and does not touch `CHANGELOG.md`.

## Plan: transactional `UpdateCell`, key columns checked against the table

**Type:** bug (issue #10)
**Objective:** `UpdateCell` either changes exactly one row, or changes nothing
and returns an error.
**Why:** two defects found while writing the tests of #9, both able to rewrite
rows the user never pointed at; the next `Save` would persist them.

1. The `UPDATE` runs outside a transaction and the "affected N rows, expected 1"
   check comes after it. A key matching several rows returns the error but the
   rows are already modified.
2. A key column that does not exist is accepted. SQLite reads an unknown
   double-quoted name in a `WHERE` clause as a string literal, so
   `{"BOGUS": "BOGUS"}` becomes `'BOGUS' = 'BOGUS'`: true for every row. On a
   one-row table the call succeeds; on a larger table it combines with point 1
   and rewrites the whole column. `handleUpdate` (`internal/web`) passes the
   client's `pk` map through unchecked.

**Layer(s):** `save`.

## Phase 0 (2026-12-31)

- Base: `main` at `9b521f5`, working tree clean.
- `nix develop --command just ci`: green.
- Both points reproduced by the regression tests of step 2, including the
  multi-row case of point 2 that issue #10 lists as not observed.

## Scope

- **In**: `UpdateCell` in `internal/save/query.go` and its tests.
- **Out**: `internal/web` (it gets the fix through `UpdateCell`), `Exec` (raw SQL
  stays the power-user escape hatch), the UI.

## Technical decisions

1. **Names are resolved against `PRAGMA table_info` before any SQL is built.**
   The table must have columns (an unknown table is refused here), the target
   column and every key column must be one of them. Comparison ignores ASCII
   case, as SQLite does for column names, and the statement is built with the
   name as declared in the schema.
2. **`rowid` is no longer accepted as a key column** unless the table declares a
   column of that name. It used to work by accident of quoting, and it has the
   same literal fallback as point 2 on a `WITHOUT ROWID` table. The UI never
   sends it: it builds the key from the columns flagged `primaryKey`, and offers
   no edit on a table without primary key.
3. **The `UPDATE` runs in a transaction**, committed only when exactly one row
   is affected, rolled back otherwise.
4. Error messages name the offending table or column.

### Files touched
- [ ] `internal/save/query.go`
- [ ] `internal/save/query_test.go`

### Atomic steps
#### Step 1: plan
**Commit:** `docs(plans): plan the UpdateCell atomicity fix`
#### Step 2: failing regression tests
**Verification:** `go test ./internal/save/` fails on the new tests only.
**Commit:** `test(save): reproduce UpdateCell changing rows it reports as refused`
#### Step 3: fix
**Verification:** `nix develop --command just ci`
**Commit:** `fix(save): make UpdateCell atomic and check its key columns`

### Quality gates
- [ ] `just ci` passes
- [ ] Atomic commits on a dedicated branch

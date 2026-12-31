# v0.17.2 — fix: `Save` keeps the passphrase and the file mode

> One chantier of the next patch release (see also `plan.md`, issue #5).
> This plan bumps no version and does not touch `CHANGELOG.md`.

## Plan: write back with what the file was opened with

**Type:** bug (issue #11)
**Objective:** a save written by the editor opens with the same passphrase and
has the same permissions as before.
**Why:** two defects found while writing the tests of #9.

1. `Save()` always encrypts with `sqlcipher.Passphrase`, whatever passphrase
   `Open` was given. A file opened with another passphrase and saved no longer
   opens with it. Latent: the only caller (`internal/web/session.go`) passes
   `""`, which means the game's constant.
2. `atomicWrite` renames a file made by `os.CreateTemp`, whose mode is `0600`,
   over the save: a `0644` save becomes `0600`.

**Layer(s):** `save`.

## Phase 0 (2026-12-31)

- Base: `main` at `9b521f5`, working tree clean.
- `nix develop --command just ci`: green.
- Both points reproduced by the regression tests of step 2.

## Scope

- **In**: `Save`, `Open`, `atomicWrite` in `internal/save/save.go`, and tests.
- **Out**: the backup file keeps being created `0644` (subject to the umask);
  file owner and group are not restored; no new option.

## Technical decisions

1. **`Save` remembers the passphrase resolved by `Open`** (after the "empty
   means the game's constant" default) in an unexported field and encrypts with
   it.
2. **`atomicWrite` gives the temp file the permission bits of the file it is
   about to replace**, before the rename, so the target never exists with a
   wrong mode. When there is no file to replace, the temp file's `0600` stays,
   as today. On Windows `Chmod` only carries the read-only bit, which is what a
   replaced file should keep anyway.
3. A failing `Chmod` aborts the write and removes the temp file, like every
   other step of `atomicWrite`: the original is left untouched.

### Files touched
- [ ] `internal/save/save.go`
- [ ] `internal/save/save_test.go`

### Atomic steps
#### Step 1: plan
**Commit:** `docs(plans): plan the Save passphrase and file mode fix`
#### Step 2: failing regression tests
**Verification:** `go test ./internal/save/` fails on the new tests only.
**Commit:** `test(save): reproduce Save dropping the passphrase and the file mode`
#### Step 3: fix
**Verification:** `nix develop --command just ci`
**Commit:** `fix(save): re-encrypt with the opening passphrase and keep the file mode`

### Quality gates
- [ ] `just ci` passes
- [ ] Atomic commits on a dedicated branch

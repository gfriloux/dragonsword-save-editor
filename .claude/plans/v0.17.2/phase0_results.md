# Phase 0 — audit (v0.17.2, issue #5)

Date: 2026-12-27

- Branch base: `main` at `c5cb840` (one commit after tag `v0.17.1`).
- Working tree: clean.
- `nix develop --command just ci` (go 1.26.5): **green**
  - fmt-check, vet, staticcheck: no findings
  - `go test ./...`: all packages OK
  - `go build ./...`: OK
- Claim of issue #5 checked: `Server.ServeHTTP` hands every request straight to
  the mux; no handler reads `Origin`, `Referer` or `Host`.

Work proceeds on `fix/web-origin-host-check`.

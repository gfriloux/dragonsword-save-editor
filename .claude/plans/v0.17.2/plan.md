# v0.17.2 — fix: refuse cross-origin and rebinding requests on the local API

> Directory name assumes the next patch release. This plan bumps no version and
> does not touch `CHANGELOG.md`.

## Plan: Origin and Host checks on the local server

**Type:** bug (security hardening, issue #5)
**Objective:** a web page open in the user's browser can no longer drive the
editor's API.
**Why:** every handler is a bare `http.HandleFunc` and decodes its body with
`json.NewDecoder`, whatever the `Content-Type`. A `text/plain` POST is a CORS
"simple request", sent without preflight, so any page can issue blind writes to
`http://127.0.0.1:<port>/api/update`, `/api/open`, `/api/config/game-dir`, … once
it knows the port. Nothing checks `Host` either, so a DNS-rebinding page can also
**read** the API as if it were same-origin.
**Layer(s):** `web`, `cmd`, `docs`.

## Scope

- **In**: one guard in front of the whole mux (static files and `/api/*`), wired
  from `cmd/dsa-save-editor` with the address the listener really bound.
- **Out**: no CLI option, no token, no new dependency, no change to
  `internal/web/static/` (the UI issues same-origin requests and is untouched).

## Technical decisions

1. **Cross-origin writes: `http.CrossOriginProtection` (Go 1.25+, stdlib).** It
   rejects non-safe methods (anything but GET/HEAD/OPTIONS) whose `Sec-Fetch-Site`
   is not `same-origin`/`none`, or, without that header, whose `Origin` host does
   not equal `Host`. Requests with neither header (curl, scripts) pass. No
   state-changing handler accepts GET, so safe methods need no Origin check.
2. **`Host` validation on every request, written by hand** (the stdlib has
   nothing for it). The `Host` header must designate the listening socket:
   - the port must be the listening port;
   - the host must be an IP literal equal to the listening IP, or `localhost`
     when that IP is a loopback address;
   - when listening on a wildcard address (`-addr :8080`), any IP literal and
     `localhost` are accepted. A rebinding attack needs a DNS *name* in `Host`;
     an IP literal there means the browser really targeted that IP.
   A DNS name other than `localhost` is always refused, including the machine's
   own hostname (see limits).
3. **Safe default.** A `Server` whose listening address was never set accepts
   loopback hosts only (`localhost`, `127.0.0.0/8`, `::1`), on any port.
4. **Refusals are `403` with the usual `{"error": …}` JSON body.**

## Limits

- Reaching the editor through a hostname (`http://my-pc:8080/`) is refused; use
  the IP. The URL the editor prints and opens is always in IP form.
- Old browsers that send neither `Origin` nor `Sec-Fetch-Site` on a cross-origin
  POST are not covered (none current).

### Files touched
- [ ] `internal/web/origin.go` (new), `internal/web/web.go`
- [ ] `internal/web/origin_test.go` (new), `internal/web/session_test.go`
- [ ] `cmd/dsa-save-editor/main.go`
- [ ] `DESIGN.md`

### Atomic steps
#### Step 1: plan
**Commit:** `docs(plans): plan the local API origin and host checks`
#### Step 2: failing regression tests
**Description:** cross-origin write refused, same-origin write accepted, write
without `Origin` accepted, rebinding-style `Host` refused. Test helpers now send
a loopback `Host` instead of httptest's `example.com`.
**Verification:** `go test ./internal/web/` fails on the two refusal tests.
**Commit:** `test(web): reproduce cross-origin and rebinding requests being accepted`
#### Step 3: fix
**Description:** the guard, its wiring in `main`, tests of the listening-address
rules, `DESIGN.md`.
**Verification:** `nix develop --command just ci`
**Commit:** `fix(web): refuse cross-origin writes and foreign Host headers`

### Quality gates
- [ ] `just ci` passes
- [ ] Docs synced (same commit)
- [ ] Atomic commits on a dedicated branch

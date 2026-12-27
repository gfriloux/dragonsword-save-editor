# Manual tests — v0.17.2 (origin and host checks)

Not automated: a real browser. Run `dsa-save-editor -addr 127.0.0.1:8765`.

## The UI is unchanged
- [ ] The page opened by the editor loads, lists the saves, opens a slot.
- [ ] An edit (e.g. a currency) then « Écrire dans la save » succeeds.
- [ ] `http://localhost:8765/` works the same way.

## Foreign pages are refused
- [ ] From the devtools console of any other site:
      `fetch("http://127.0.0.1:8765/api/config/game-dir", {method:"POST", headers:{"Content-Type":"text/plain"}, body:'{"dir":"/tmp"}'})`
      — the editor answers 403 (Network tab) and the game folder is unchanged.

## Scripts still work
- [ ] `curl http://127.0.0.1:8765/api/config` answers 200.
- [ ] `curl -H 'Host: evil.example:8765' http://127.0.0.1:8765/api/config` answers 403.

package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gfriloux/dragonsword-save-editor/internal/save"
)

// fakeGameDir returns a folder the API accepts as a game folder.
func fakeGameDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(save.SaveGamesDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// send issues a request with explicit Host and Origin headers (origin "" sends
// none, as curl does).
func send(t *testing.T, s *Server, method, host, origin, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rr := httptest.NewRecorder()
	s.ServeHTTP(rr, req)
	return rr
}

func gameDir(t *testing.T, s *Server) string {
	t.Helper()
	var cfg struct {
		GameDir string `json:"gameDir"`
	}
	if err := json.Unmarshal(get(t, s, "/api/config").Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.GameDir
}

// A page from another site must not be able to write through the API, even
// with a text/plain body that needs no CORS preflight (issue #5).
func TestCrossOriginWriteRefused(t *testing.T) {
	for _, origin := range []string{
		"http://evil.example",
		"http://127.0.0.1:9999", // another local server: same host, other port
		"null",                  // sandboxed iframe, file:// page
	} {
		s := newTestServer(t)
		body := `{"dir":` + jsonStr(fakeGameDir(t)) + `}`
		rr := send(t, s, http.MethodPost, testHost, origin, "/api/config/game-dir", body)
		if rr.Code != http.StatusForbidden {
			t.Errorf("Origin %q: want 403, got %d (%s)", origin, rr.Code, rr.Body)
		}
		if dir := gameDir(t, s); dir != "" {
			t.Errorf("Origin %q: the write went through, game dir is %q", origin, dir)
		}
	}
}

func TestSameOriginWriteAccepted(t *testing.T) {
	for _, origin := range []string{
		"http://" + testHost, // the bundled UI
		"",                   // curl, scripts
	} {
		s := newTestServer(t)
		dir := fakeGameDir(t)
		rr := send(t, s, http.MethodPost, testHost, origin, "/api/config/game-dir", `{"dir":`+jsonStr(dir)+`}`)
		if rr.Code != http.StatusOK {
			t.Errorf("Origin %q: want 200, got %d (%s)", origin, rr.Code, rr.Body)
		}
		if got := gameDir(t, s); got != dir {
			t.Errorf("Origin %q: game dir is %q, want %q", origin, got, dir)
		}
	}
}

// DNS rebinding: the attacker's name resolves to 127.0.0.1, so the browser
// sees its page and the API as one origin. Only the Host header gives it away.
func TestRebindingHostRefused(t *testing.T) {
	const evil = "evil.example:8765"
	s := newTestServer(t)

	if rr := send(t, s, http.MethodGet, evil, "", "/api/config", ""); rr.Code != http.StatusForbidden {
		t.Errorf("read with Host %s: want 403, got %d", evil, rr.Code)
	}
	if rr := send(t, s, http.MethodGet, evil, "", "/", ""); rr.Code != http.StatusForbidden {
		t.Errorf("UI with Host %s: want 403, got %d", evil, rr.Code)
	}
	body := `{"dir":` + jsonStr(fakeGameDir(t)) + `}`
	rr := send(t, s, http.MethodPost, evil, "http://"+evil, "/api/config/game-dir", body)
	if rr.Code != http.StatusForbidden {
		t.Errorf("write with Host %s: want 403, got %d (%s)", evil, rr.Code, rr.Body)
	}
	if dir := gameDir(t, s); dir != "" {
		t.Errorf("the write went through, game dir is %q", dir)
	}
}

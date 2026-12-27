package web

import (
	"encoding/json"
	"net"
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

// Once the listening address is known, Host must designate that very socket.
func TestHostMustMatchListenAddr(t *testing.T) {
	cases := []struct {
		listen string
		host   string
		want   bool
	}{
		{"127.0.0.1:8765", "127.0.0.1:8765", true},
		{"127.0.0.1:8765", "localhost:8765", true},
		{"127.0.0.1:8765", "LOCALHOST:8765", true},
		{"127.0.0.1:8765", "127.0.0.1:9999", false}, // wrong port
		{"127.0.0.1:8765", "127.0.0.1", false},      // implies port 80
		{"127.0.0.1:8765", "192.168.1.10:8765", false},
		{"127.0.0.1:8765", "evil.example:8765", false},
		{"127.0.0.1:8765", "127.0.0.1.evil.example:8765", false},
		{"127.0.0.1:8765", "", false},
		{"127.0.0.1:80", "127.0.0.1", true},
		{"[::1]:8765", "[::1]:8765", true},
		{"[::1]:8765", "localhost:8765", true},
		{"[::1]:8765", "127.0.0.1:8765", false},
		{"192.168.1.10:8765", "192.168.1.10:8765", true},
		{"192.168.1.10:8765", "localhost:8765", false},
		// Wildcard listener: any IP literal, never a name.
		{"[::]:8765", "[::]:8765", true}, // the URL the editor opens
		{"[::]:8765", "192.168.1.10:8765", true},
		{"0.0.0.0:8765", "localhost:8765", true},
		{"0.0.0.0:8765", "evil.example:8765", false},
		{"0.0.0.0:8765", "192.168.1.10:9999", false},
	}
	for _, c := range cases {
		addr, err := net.ResolveTCPAddr("tcp", c.listen)
		if err != nil {
			t.Fatal(err)
		}
		s := newTestServer(t)
		s.SetListenAddr(addr)
		req := httptest.NewRequest(http.MethodGet, "http://placeholder/api/config", nil)
		req.Host = c.host
		rr := httptest.NewRecorder()
		s.ServeHTTP(rr, req)
		if got := rr.Code == http.StatusOK; got != c.want || (!got && rr.Code != http.StatusForbidden) {
			t.Errorf("listen %s, Host %q: got %d, want accepted=%v", c.listen, c.host, rr.Code, c.want)
		}
	}
}

// Without a listening address (SetListenAddr not called) only loopback hosts
// are served.
func TestDefaultHostsAreLoopback(t *testing.T) {
	s := newTestServer(t)
	for host, want := range map[string]int{
		"127.0.0.1:1234":    http.StatusOK,
		"localhost:1234":    http.StatusOK,
		"[::1]:1234":        http.StatusOK,
		"192.168.1.10:1234": http.StatusForbidden,
		"evil.example":      http.StatusForbidden,
	} {
		if rr := send(t, s, http.MethodGet, host, "", "/api/config", ""); rr.Code != want {
			t.Errorf("Host %q: got %d, want %d", host, rr.Code, want)
		}
	}
}

// A browser also labels the request itself; a cross-site label is refused even
// when Origin is missing.
func TestSecFetchSite(t *testing.T) {
	for site, want := range map[string]int{
		"same-origin": http.StatusOK,
		"none":        http.StatusOK,
		"cross-site":  http.StatusForbidden,
		"same-site":   http.StatusForbidden,
	} {
		s := newTestServer(t)
		body := `{"dir":` + jsonStr(fakeGameDir(t)) + `}`
		req := httptest.NewRequest(http.MethodPost, "http://"+testHost+"/api/config/game-dir", strings.NewReader(body))
		req.Header.Set("Sec-Fetch-Site", site)
		rr := httptest.NewRecorder()
		s.ServeHTTP(rr, req)
		if rr.Code != want {
			t.Errorf("Sec-Fetch-Site %q: got %d, want %d", site, rr.Code, want)
		}
	}
}

// Refusals keep the API's JSON error shape, which the UI displays.
func TestRefusalIsJSON(t *testing.T) {
	s := newTestServer(t)
	for _, rr := range []*httptest.ResponseRecorder{
		send(t, s, http.MethodPost, testHost, "http://evil.example", "/api/save", ""),
		send(t, s, http.MethodGet, "evil.example", "", "/api/config", ""),
	} {
		var body map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || body["error"] == "" {
			t.Errorf("refusal body is not a JSON error: %q", rr.Body)
		}
	}
}

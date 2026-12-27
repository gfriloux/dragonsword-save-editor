package web

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
)

// The server is meant for one user on one machine, but any page open in that
// user's browser can reach it too. Two checks keep such pages out:
//
//   - hostGuard refuses a request whose Host header does not designate the
//     socket the server listens on. A DNS-rebinding page reaches the server
//     under its own name, which makes the browser treat the API as same-origin
//     and hand over the responses; the Host header still carries that name.
//   - http.CrossOriginProtection refuses a state-changing request (anything but
//     GET, HEAD, OPTIONS) sent by a page of another origin, going by
//     Sec-Fetch-Site or, without it, by comparing Origin to Host. Such a write
//     needs no CORS preflight when its body is text/plain, and the handlers
//     decode JSON whatever the Content-Type.
//
// A client that sends neither Origin nor Sec-Fetch-Site (curl, a script) passes
// the second check, so it only has to address the server by its own address.

var (
	errForeignHost   = errors.New("request refused: the Host header is not this editor's address")
	errForeignOrigin = errors.New("request refused: it comes from another site")
)

// hostGuard tells whether a Host header designates the listening socket.
type hostGuard struct {
	ip   netip.Addr // listening IP; the zero Addr before SetListenAddr
	port string     // listening port; "" accepts any port
}

// SetListenAddr records the address the server is bound to, so that only
// requests addressed to it are served. Until it is called the server accepts
// loopback hosts only, on any port.
//
// Call it before serving: it is not synchronized with ServeHTTP.
func (s *Server) SetListenAddr(addr net.Addr) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return // keep the loopback-only default
	}
	ap := tcp.AddrPort()
	s.guard = hostGuard{ip: ap.Addr().Unmap().WithZone(""), port: strconv.Itoa(int(ap.Port()))}
}

// allows reports whether hostport, a request's Host header, is acceptable.
func (g hostGuard) allows(hostport string) bool {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		// No port in the header: the client used the scheme's default one.
		host, port = strings.Trim(hostport, "[]"), "80"
	}
	if g.port != "" && port != g.port {
		return false
	}
	anyLocal := !g.ip.IsValid() // SetListenAddr was not called
	if strings.EqualFold(host, "localhost") {
		return anyLocal || g.ip.IsLoopback() || g.ip.IsUnspecified()
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		// A DNS name: this is what a rebinding attack looks like.
		return false
	}
	ip = ip.Unmap().WithZone("")
	switch {
	case anyLocal:
		return ip.IsLoopback()
	case g.ip.IsUnspecified():
		// Bound to every interface. Rebinding needs a name in Host; an IP
		// literal there is the address the client really connected to.
		return true
	default:
		return ip == g.ip
	}
}

// protect wraps next with the Host and cross-origin checks.
func (s *Server) protect(next http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusForbidden, errForeignOrigin)
	}))
	inner := cop.Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.guard.allows(r.Host) {
			writeErr(w, http.StatusForbidden, errForeignHost)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

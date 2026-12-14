package dashboard

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/time/rate"
)

var (
	// Browsers allow double hyphens inside ordinary DNS labels. Check
	// leading/trailing hyphens separately while validating punycode.
	dnsLookup  = idna.New(idna.MapForLookup(), idna.CheckHyphens(false), idna.BidiRule())
	dnsLabel   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	numericTLD = regexp.MustCompile(`^([0-9]+|0x[0-9a-f]*)$`)
)

// Require the exact spelling used in invitations and by the proxy. In
// particular, browsers remove :443 and can interpret numeric hosts as IPv4.
func validGuestOrigin(origin string) bool {
	authority, ok := strings.CutPrefix(origin, "https://")
	if !ok {
		return false
	}
	name, port, explicit := strings.Cut(authority, ":")
	if explicit {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || n == 443 || port != strconv.Itoa(n) {
			return false
		}
	}
	if len(name) > 253 || !strings.Contains(name, ".") {
		return false
	}
	labels := strings.Split(name, ".")
	for _, label := range labels {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	canonical, err := dnsLookup.ToASCII(name)
	return err == nil && canonical == name && !numericTLD.MatchString(labels[len(labels)-1])
}

// Only the isolated guest page and two connector protocols run here. They share
// one budget, regardless of any forwarded client or authority headers.
func newGuestIngress(host string, service *Service) http.Handler {
	limit := rate.NewLimiter(10, 30)
	active := make(chan struct{}, 8)
	h := handler{service: service}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		responseHeaders(w)
		if !limit.Allow() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		proto := r.Header.Values("X-Forwarded-Proto")
		if r.Host != host || len(proto) != 1 || proto[0] != "https" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		select {
		case active <- struct{}{}:
			defer func() { <-active }()
		default:
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.URL.Path == "/guest/wake" {
			service.serveGuestWake(w, r)
			return
		}
		if r.URL.Path == "/guest" || strings.HasPrefix(r.URL.Path, "/guest.") || r.URL.Path == "/guest/claim" {
			serveGuestPage(w, r, service)
			return
		}
		if route, ok := strings.CutPrefix(r.URL.Path, "/api/remote/"); ok {
			if connectorRequest(w, r) {
				h.remoteOperation(w, r, route)
			}
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/guest/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		h.guest(w, r)
	})
}

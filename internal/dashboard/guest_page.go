package dashboard

import (
	"embed"
	"net/http"
	"path"
)

//go:embed guestpage/index.html guestpage/guest.css guestpage/guest.js
var guestFiles embed.FS

// The isolated guest origin has no sessions, owner routes or dashboard
// assets. This browser-only exchange is for clients whose secure input can
// accept a static bearer but cannot persist the result of an API call.
func serveGuestPage(w http.ResponseWriter, r *http.Request, service *Service) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	if r.RequestURI != r.URL.Path {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	name := r.URL.Path
	switch name {
	case "/guest/claim":
		if !requireMethod(w, r, "POST") {
			return
		}
		origins, sites := r.Header.Values("Origin"), r.Header.Values("Sec-Fetch-Site")
		if len(origins) != 1 || origins[0] != service.guestOrigin || len(sites) > 1 || len(sites) == 1 && sites[0] != "same-origin" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		for _, field := range []string{"Cookie", "X-Agent-Client", "X-Owner-Session", "X-Owner-Flow"} {
			if len(r.Header.Values(field)) != 0 {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		handler{service: service}.guestOperation(w, r, "join")
		return
	case "/guest":
		name = "/index.html"
	case "/guest.js", "/guest.css":
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !requireMethod(w, r, "GET") {
		return
	}
	data, err := guestFiles.ReadFile("guestpage" + name)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", assetTypes[path.Ext(name)])
	w.Write(data)
}

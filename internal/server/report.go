package server

import (
	"net/http"
	"net/url"
	"strings"
)

// issueForm is the repository's "Report a problem" issue form.
const issueForm = "https://github.com/JavierPoduje/battlesship/issues/new"

// reportRoute serves /report: one short address both clients can print,
// sent on to the GitHub issue form with what we know filled in (version,
// browser or terminal, and the page the player came from).
func reportRoute(mux *http.ServeMux, version, public string) {
	mux.HandleFunc("GET /report", func(w http.ResponseWriter, r *http.Request) {
		q := url.Values{"template": {"problem.yml"}, "version": {version}}
		if where := r.URL.Query().Get("from"); where == "browser" || where == "terminal" {
			q.Set("where", where)
		}
		// Only a path on this site, so the link cannot point anywhere else.
		if p := r.URL.Query().Get("page"); strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && len(p) <= 200 {
			q.Set("link", strings.TrimSuffix(public, "/")+p)
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, issueForm+"?"+q.Encode(), http.StatusFound)
	})
}

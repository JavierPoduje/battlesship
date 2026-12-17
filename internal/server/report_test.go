package server

import (
	"net/http"
	"net/url"
	"testing"
	"testing/fstest"
)

func TestReportFillsTheIssueForm(t *testing.T) {
	s := newTestServer(fstest.MapFS{})
	r := get(t, s, "/report?from=browser&page=/g/abc")
	if r.Code != http.StatusFound {
		t.Fatalf("code %d", r.Code)
	}
	u, _ := url.Parse(r.Header().Get("Location"))
	q := u.Query()
	if u.Host != "github.com" || q.Get("template") != "problem.yml" || q.Get("version") != "test" ||
		q.Get("where") != "browser" || q.Get("link") == "" {
		t.Fatalf("location %s", u)
	}
	// Unknown values are dropped, and the page must be a path on this site.
	u, _ = url.Parse(get(t, s, "/report?from=x&page=//evil.example").Header().Get("Location"))
	if u.Query().Has("where") || u.Query().Has("link") {
		t.Fatalf("location %s", u)
	}
}

package cli

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCampusCalendarHTTPZeroBrowser(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/xl/list.htm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body>
			<a href="/xl/2026-2027/page.htm">东南大学2026-2027学年校历</a>
			<a href="/xl/2025-2026/page.htm">东南大学2025-2026学年校历</a>
		</body></html>`))
	})
	mux.HandleFunc("/xl/2026-2027/page.htm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>2026-2027学年校历</title></head><body>
			<h1>东南大学2026-2027学年校历</h1>
			<a href="/_upload/article/files/2026-2027.pdf">2026-2027学年校历PDF</a>
		</body></html>`))
	})
	mux.HandleFunc("/xl/2025-2026/page.htm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><h1>东南大学2025-2026学年校历</h1><p>无附件</p></body></html>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	prev := campusCalendarBaseURL
	campusCalendarBaseURL = srv.URL
	defer func() { campusCalendarBaseURL = prev }()

	// Ensure zero browser binary is needed
	t.Setenv("SEU_CLI_BROWSER", "")
	t.Setenv("SEU_CLI_BROWSER_BACKEND", "ego")
	t.Setenv("PATH", t.TempDir())

	got := readResult(t, 0, "campus", "calendar")
	if got["state"] != "ok" || got["mode"] != "http" || got["year"] != "2026-2027" {
		t.Fatalf("unexpected calendar result: %v", got)
	}
	atts := got["attachments"].([]any)
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %v", atts)
	}

	missingYear := readResult(t, 1, "campus", "calendar", "--year", "2028-2029")
	if missingYear["state"] != "year_not_found" {
		t.Fatalf("expected year_not_found: %v", missingYear)
	}

	noAtt := readResult(t, 1, "campus", "calendar", "--year", "2025-2026")
	if noAtt["state"] != "attachments_missing" {
		t.Fatalf("expected attachments_missing: %v", noAtt)
	}
}

package cli

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCampusCalendarHTTPZeroBrowser(t *testing.T) {
	mux := http.NewServeMux()
	// Mirrors live jwc.seu.edu.cn/xl/list.htm: current year attachments directly on /xl/list.htm
	// and year-switch links using /dndxYYYYwYYYYxnxl/list.htm!
	mux.HandleFunc("/xl/list.htm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>东南大学2026-2027学年校历</title></head><body>
			<a href="/dndx2026w2027xnxl/list.htm" title="东南大学2026-2027学年校历" target="_self">2026-2027</a>
			<a href="/dndx2025w2026xnxl/list.htm" title="东南大学2025-2026学年校历" target="_self">2025-2026</a>
			<a href="/_upload/article/files/2026-2027.pdf" title="2026-2027学年校历PDF">校历PDF</a>
		</body></html>`))
	})
	mux.HandleFunc("/dndx2026w2027xnxl/list.htm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>东南大学2026-2027学年校历</title></head><body>
			<a href="/_upload/article/files/2026-2027.pdf" title="2026-2027学年校历PDF">校历PDF</a>
		</body></html>`))
	})
	mux.HandleFunc("/dndx2025w2026xnxl/list.htm", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>东南大学2025-2026学年校历</title></head><body><p>无附件</p></body></html>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	prev := campusCalendarBaseURL
	campusCalendarBaseURL = srv.URL
	defer func() { campusCalendarBaseURL = prev }()

	t.Setenv("SEU_CLI_BROWSER", "")
	t.Setenv("SEU_CLI_BROWSER_BACKEND", "ego")
	t.Setenv("PATH", t.TempDir())

	// 1. Default current year parsed directly from /xl/list.htm in 1 GET
	got := readResult(t, 0, "campus", "calendar")
	if got["state"] != "ok" || got["mode"] != "http" || got["year"] != "2026-2027" {
		t.Fatalf("unexpected calendar result: %v", got)
	}
	if len(got["attachments"].([]any)) != 1 {
		t.Fatalf("expected 1 attachment, got %v", got["attachments"])
	}

	// 2. Explicit year following /dndx2026w2027xnxl/list.htm
	got26 := readResult(t, 0, "campus", "calendar", "--year", "2026-2027")
	if got26["state"] != "ok" || got26["year"] != "2026-2027" {
		t.Fatalf("unexpected explicit year result: %v", got26)
	}

	// 3. Unknown year
	missingYear := readResult(t, 1, "campus", "calendar", "--year", "2028-2029")
	if missingYear["state"] != "year_not_found" {
		t.Fatalf("expected year_not_found: %v", missingYear)
	}

	// 4. Year page with no attachments
	noAtt := readResult(t, 1, "campus", "calendar", "--year", "2025-2026")
	if noAtt["state"] != "attachments_missing" {
		t.Fatalf("expected attachments_missing: %v", noAtt)
	}
}

package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCampusGuideDirectoryAndDorm(t *testing.T) {
	t.Setenv("SEU_CLI_WIKI_BASE", "invalid")
	for _, tc := range []struct{ section, query, want string }{
		{"contacts", "网信", "025-83790808"},
		{"aed", "aed", "120"},
		{"express", "班车", "接驳车"},
	} {
		body := readResult(t, 0, "campus", "guide", tc.query, "--section", tc.section)
		if body["mode"] != "directory" || !strings.Contains(string(mustJSON(t, body["items"])), tc.want) {
			t.Fatalf("%s: unexpected result %v", tc.section, body)
		}
	}
	if code, _, _ := invoke("campus", "guide", "--section", "unknown"); code != 2 {
		t.Fatalf("invalid section: %d", code)
	}
	body := readResult(t, 0, "campus", "dorm")
	if body["mode"] != "directory" || body["portal_status"] != "login_required" || body["electricity"] == nil || body["balance"] != nil {
		t.Fatalf("unexpected dorm guide: %v", body)
	}
}

func TestCampusGuideLiveWikiAndHot(t *testing.T) {
	keyword := "梅园 & 桃园"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method: %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/v1/items":
			if r.URL.Query().Get("q") != keyword {
				t.Errorf("unexpected query: %v", r.URL.Query())
			}
			fmt.Fprint(w, `{"items":[{"title":"结果","url":"https://example.org/1"}],"page":{"hasMore":false}}`)
		case "/api/v1/hot-topics":
			fmt.Fprint(w, `{"items":[{"title":"桃园食堂","rank":2},{"title":"校际班车","rank":3}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("SEU_CLI_WIKI_BASE", server.URL)
	for _, args := range [][]string{{"campus", "guide", keyword, "--section", "wiki"}, {"campus", "guide", keyword, "--live"}, {"campus", "guide", "桃园", "--section", "hot"}} {
		body := readResult(t, 0, args...)
		if body["mode"] != "live" || body["count"] != float64(1) || !strings.HasPrefix(body["source"].(string), server.URL+"/api/v1/") {
			t.Fatalf("%v: %v", args, body)
		}
	}
}

func TestCampusGuideRejectsInvalidWikiResponse(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{{503, "unavailable"}, {200, `{"error":"upstream"}`}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) }))
		t.Setenv("SEU_CLI_WIKI_BASE", server.URL)
		code, _, _ := invoke("campus", "guide", "--section", "wiki")
		server.Close()
		if code == 0 {
			t.Fatal("reported live success for invalid response")
		}
	}
}

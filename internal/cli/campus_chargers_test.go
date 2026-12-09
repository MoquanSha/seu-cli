package cli

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCampusChargersDirectory(t *testing.T) {
	t.Setenv("SEU_CLI_CHARGER_API", "")
	body := readResult(t, 0, "campus", "chargers", "--near", "桃园", "--alert-min", "3", "--limit", "100")
	rows := body["stations"].([]any)
	if body["mode"] != "directory_only" || len(rows) < 9 || body["alert_triggered"] != nil || body["live_status_source"] != chargerLiveSource {
		t.Fatalf("unexpected directory: %v", body)
	}
	previous := -1.0
	campuses := map[string]bool{}
	for _, value := range rows {
		row := value.(map[string]any)
		campuses[row["campus"].(string)] = true
		if row["available"] != nil || row["total"] != nil || row["utilization"] != nil || row["mode"] != "directory" {
			t.Fatalf("directory fabricated live status: %v", row)
		}
		distance := row["distance_m"].(float64)
		if distance < previous || math.Abs(row["walk_minutes"].(float64)-distance/75) > 1e-9 {
			t.Fatalf("incorrect proximity order or estimate: %v", row)
		}
		previous = distance
		if !strings.Contains(row["navigation"].(map[string]any)["amap"].(string), "coordinate=wgs84") {
			t.Fatalf("missing coordinate system: %v", row)
		}
	}
	if len(campuses) != 3 {
		t.Fatalf("missing campus: %v", campuses)
	}
	filtered := readResult(t, 0, "campus", "chargers", "--campus", "spl", "--limit", "1")
	if filtered["count"] != float64(1) || filtered["stations"].([]any)[0].(map[string]any)["campus"] != "四牌楼" {
		t.Fatalf("campus filter: %v", filtered)
	}
}

func TestCampusChargersLiveAndAlert(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected request: %v", r)
		}
		fmt.Fprint(w, `{"stations":[{"name":"梅园充电棚","campus":"jlh","available":3,"total":10},{"id":"custom","name":"测试站点","campus":"四牌楼","available":1,"total":2}]}`)
	}))
	defer server.Close()
	t.Setenv("SEU_CLI_CHARGER_API", server.URL)
	body := readResult(t, 0, "campus", "chargers", "--alert-min", "3", "--limit", "1")
	if body["mode"] != "live" || body["live_status_source"] != server.URL || body["alert_triggered"] != true || body["total_count"] != float64(2) || body["count"] != float64(1) || len(body["recommendations"].([]any)) != 1 {
		t.Fatalf("unexpected live report: %v", body)
	}
	row := body["stations"].([]any)[0].(map[string]any)
	if row["available"] != float64(3) || row["utilization"] != 0.7 || row["navigation"] == nil || row["source"] != server.URL {
		t.Fatalf("unexpected live station: %v", row)
	}
	body = readResult(t, 0, "campus", "chargers", "--alert-min", "4")
	if body["alert_triggered"] != false {
		t.Fatalf("unexpected alert: %v", body)
	}
	body = readResult(t, 0, "campus", "chargers", "--endpoint", "")
	if body["mode"] != "directory_only" {
		t.Fatalf("explicit endpoint should override environment: %v", body)
	}
}

func TestCampusChargersHonestFallback(t *testing.T) {
	t.Setenv("SEU_CLI_CHARGER_API", "")
	for _, response := range []string{`{"stations":[{"name":"缺失计数"}]}`, `invalid`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, response) }))
		body := readResult(t, 0, "campus", "chargers", "--endpoint", server.URL, "--alert-min", "2")
		server.Close()
		if body["mode"] != "directory_only" || body["live_error"] == nil || body["alert_triggered"] != nil || len(body["recommendations"].([]any)) != 0 {
			t.Fatalf("incorrect fallback: %v", body)
		}
	}
	for _, args := range [][]string{{"--limit", "0"}, {"--alert-min", "-1"}, {"--campus", "unknown"}, {"--near", "不存在的地标"}} {
		if code, _, _ := invoke(append([]string{"campus", "chargers"}, args...)...); code == 0 {
			t.Fatalf("accepted invalid args: %v", args)
		}
	}
}

func TestCampusChargersDecode(t *testing.T) {
	for _, body := range []string{"", `null`, `{}`, `{"data":null}`, `[{}]`, `[{"id":"x","available":1}]`, `[{"id":"x","available":3,"total":2}]`, `[{"id":"x","available":1.5,"total":2}]`, `[{"id":"x","available":1,"total":2,"lat":32}]`, `[{"id":"x","available":1,"total":2,"lat":91,"lng":118}]`, `[{"id":"x","available":1,"total":2,"utilization":2}]`, `[{"id":"x","available":1,"total":2},{"id":"x","available":1,"total":2}]`} {
		if _, err := decodeCampusChargers([]byte(body)); err == nil {
			t.Errorf("accepted invalid live response: %s", body)
		}
	}
	for _, body := range []string{`[]`, `{"data":[]}`, `{"chargers":[{"id":"x","available":0,"total":0}]}`} {
		if _, err := decodeCampusChargers([]byte(body)); err != nil {
			t.Errorf("rejected valid response %s: %v", body, err)
		}
	}
}

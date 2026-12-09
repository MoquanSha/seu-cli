package cli

import (
	"math"
	"net/url"
	"testing"
)

func TestCampusMapDirectory(t *testing.T) {
	pois, err := loadCampusPOIs()
	if err != nil || len(pois) < 55 {
		t.Fatalf("directory: %d POIs, %v", len(pois), err)
	}
	ids := make(map[string]bool)
	campuses := make(map[string]bool)
	for _, p := range pois {
		if ids[p.ID] || p.ID == "" || p.Name == "" || p.Note == "" || len(p.Aliases) == 0 || p.Lat < 31 || p.Lat > 33 || p.Lng < 118 || p.Lng > 119 || mapCategories[p.Category] == "" {
			t.Fatalf("invalid POI: %+v", p)
		}
		ids[p.ID] = true
		campuses[p.Campus] = true
	}
	for _, name := range []string{"九龙湖", "四牌楼", "丁家桥"} {
		if !campuses[name] {
			t.Errorf("missing %s", name)
		}
	}
	for _, name := range []string{"老图", "李文正", "教一", "梅园食堂", "桃园"} {
		if _, err := resolveCampusPOI(pois, name, ""); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := resolveCampusPOI(pois, "南门", ""); err == nil {
		t.Error("expected ambiguous gate")
	}
}

func TestCampusMapNear(t *testing.T) {
	r, err := campusMapLookup(nil, "JLH", "dining", "桃园", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	b := r.body.(object)
	places := b["places"].([]mapPlace)
	if b["mode"] != "directory" || len(places) != 2 {
		t.Fatalf("unexpected directory: %+v", b)
	}
	for i, p := range places {
		if p.Category != "dining" || p.Campus != "九龙湖" || p.DistanceMeters == nil {
			t.Fatalf("invalid nearby facility: %+v", p)
		}
		if i > 0 && *places[i-1].DistanceMeters > *p.DistanceMeters {
			t.Error("unordered distances")
		}
	}
}

func TestCampusMapRoute(t *testing.T) {
	if d := haversineMeters(0, 0, 0, 1); math.Abs(d-111194.93) > 0.1 {
		t.Fatalf("one degree = %f", d)
	}
	r, err := campusMapLookup([]string{"桃园", "李文正"}, "", "", "", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	route := r.body.(object)["route"].(object)
	start, end := route["from"].(mapPlace), route["to"].(mapPlace)
	d := haversineMeters(start.Lat, start.Lng, end.Lat, end.Lng)
	if route["distance_m"] != int(math.Round(d)) || route["walking_minutes"] != int(math.Ceil(d/75)) || route["cycling_minutes"] != int(math.Ceil(d/220)) {
		t.Fatalf("unexpected route: %+v", route)
	}
	for _, s := range []string{end.AmapURL, end.BaiduURL} {
		u, e := url.Parse(s)
		if e != nil || u.Scheme != "https" || u.Query().Get("position") == "" && u.Query().Get("location") == "" {
			t.Errorf("invalid map link %s", s)
		}
	}
	flagRoute, err := campusMapLookup(nil, "", "", "桃园", "李文正", 1)
	if err != nil || flagRoute.body.(object)["route"].(object)["distance_m"] != route["distance_m"] {
		t.Fatalf("flag route: %v", err)
	}
	for _, test := range []struct {
		campus, category, to string
		limit                int
	}{{"bogus", "", "", 1}, {"", "bogus", "", 1}, {"", "", "教一", 1}, {"", "", "", 0}} {
		if _, err := campusMapLookup(nil, test.campus, test.category, "", test.to, test.limit); err == nil {
			t.Errorf("accepted invalid options: %+v", test)
		}
	}
}

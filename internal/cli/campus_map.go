package cli

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/spf13/cobra"
)

//go:embed campus_map_data.json
var campusMapData []byte

type campusPOI struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Aliases  []string `json:"aliases"`
	Campus   string   `json:"campus"`
	Category string   `json:"category"`
	Lat      float64  `json:"lat"`
	Lng      float64  `json:"lng"`
	Hours    string   `json:"hours,omitempty"`
	Note     string   `json:"note"`
}

var campusPOIsOnce sync.Once
var campusPOIsCache []campusPOI
var campusPOIsErr error

func loadCampusPOIs() ([]campusPOI, error) {
	var data struct {
		POI []campusPOI `json:"poi"`
	}
	campusPOIsOnce.Do(func() {
		campusPOIsErr = json.Unmarshal(campusMapData, &data)
		campusPOIsCache = data.POI
	})
	pois := append([]campusPOI(nil), campusPOIsCache...)
	for i := range pois {
		pois[i].Aliases = append([]string(nil), pois[i].Aliases...)
	}
	return pois, campusPOIsErr
}

func mapKey(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), "")) }

func normalizeCampus(s string) (string, error) {
	switch strings.TrimSuffix(mapKey(s), "校区") {
	case "":
		return "", nil
	case "九龙湖", "jlh", "jiulonghu":
		return "九龙湖", nil
	case "四牌楼", "spl", "sipailou":
		return "四牌楼", nil
	case "丁家桥", "djq", "dingjiaqiao":
		return "丁家桥", nil
	default:
		return "", fmt.Errorf("未知校区 %q，可选九龙湖、四牌楼、丁家桥", s)
	}
}

var mapCategories = map[string]string{"teaching": "教学", "library": "图书馆", "dining": "食堂", "dorm": "宿舍", "sports": "体育", "medical": "校医院", "gate": "校门", "shuttle_stop": "接驳车", "service": "服务", "charger": "充电桩"}

func poiMatch(p campusPOI, key string) int {
	if key == "" {
		return 1
	}
	rank := 0
	for _, label := range append([]string{p.Name, p.ID, p.Campus + p.Name}, p.Aliases...) {
		s := mapKey(label)
		if key == s {
			return 2
		}
		if strings.Contains(s, key) {
			rank = 1
		}
	}
	return rank
}

func resolveCampusPOI(pois []campusPOI, keyword, campus string) (campusPOI, error) {
	key := mapKey(keyword)
	if key == "" {
		return campusPOI{}, fmt.Errorf("地标名称不能为空")
	}
	var matches []campusPOI
	best := 0
	for _, p := range pois {
		if campus != "" && campus != p.Campus {
			continue
		}
		rank := poiMatch(p, key)
		if rank == 0 || rank < best {
			continue
		}
		if rank > best {
			matches = nil
			best = rank
		}
		matches = append(matches, p)
	}
	switch len(matches) {
	case 0:
		return campusPOI{}, fmt.Errorf("查不到地标 %q，请用 campus map 搜索名称", keyword)
	case 1:
		return matches[0], nil
	default:
		names := make([]string, 0, len(matches))
		for _, p := range matches {
			names = append(names, p.Campus+"·"+p.Name+" ("+p.ID+")")
		}
		return campusPOI{}, fmt.Errorf("地标 %q 对应多处，请指定校区或点位 ID：%s", keyword, strings.Join(names, "、"))
	}
}

func haversineMeters(lat1, lng1, lat2, lng2 float64) float64 {
	const rad = math.Pi / 180
	dLat := math.Sin((lat2 - lat1) * rad / 2)
	dLng := math.Sin((lng2 - lng1) * rad / 2)
	a := dLat*dLat + math.Cos(lat1*rad)*math.Cos(lat2*rad)*dLng*dLng
	return 2 * 6371000 * math.Asin(math.Sqrt(math.Min(1, a)))
}

func mapLinks(p campusPOI) (string, string) {
	name := url.QueryEscape(p.Name)
	amap := fmt.Sprintf("https://uri.amap.com/marker?position=%.6f,%.6f&name=%s&coordinate=wgs84", p.Lng, p.Lat, name)
	baidu := fmt.Sprintf("https://api.map.baidu.com/marker?location=%.6f,%.6f&title=%s&content=%s&coord_type=wgs84&output=html&src=seu-cli", p.Lat, p.Lng, name, name)
	return amap, baidu
}

type mapPlace struct {
	campusPOI
	DistanceMeters *int   `json:"distance_m,omitempty"`
	AmapURL        string `json:"amap_url"`
	BaiduURL       string `json:"baidu_url"`
}

func newMapPlace(p campusPOI) mapPlace {
	a, b := mapLinks(p)
	return mapPlace{campusPOI: p, AmapURL: a, BaiduURL: b}
}

func addCampusMap(group *cobra.Command, commands *registry) {
	var campus, category, near, to string
	var limit int
	cmd := &cobra.Command{Use: "map [关键词 | 起点 终点]", Short: "搜索三校区地标、附近设施并估算直线距离", Args: cobra.MaximumNArgs(2)}
	flags := cmd.Flags()
	flags.StringVar(&campus, "campus", "", "九龙湖、四牌楼或丁家桥")
	flags.StringVar(&category, "category", "", "teaching|library|dining|dorm|sports|medical|gate|shuttle_stop|service|charger")
	flags.StringVar(&near, "near", "", "按距此地标的直线距离排序，或指定路线起点")
	flags.StringVar(&to, "to", "", "路线终点")
	flags.IntVar(&limit, "limit", 20, "最多返回的地标数")
	commands.add(group, cmd, "none", "read", func(_ *cobra.Command, args []string) (result, error) {
		return campusMapLookup(args, campus, category, near, to, limit)
	}, positional("keyword", "地标关键词或路线起点", "?", ""), positional("destination", "可选路线终点", "?", ""))
}

func campusMapLookup(args []string, campus, category, near, to string, limit int) (result, error) {
	campus, err := normalizeCampus(campus)
	if err != nil {
		return result{}, err
	}
	if limit <= 0 {
		return result{}, fmt.Errorf("--limit 必须大于零")
	}
	category = mapKey(category)
	if category != "" {
		for k, v := range mapCategories {
			if category == v {
				category = k
				break
			}
		}
		if _, ok := mapCategories[category]; !ok {
			return result{}, fmt.Errorf("未知地标类别 %q", category)
		}
	}
	keyword := ""
	switch len(args) {
	case 2:
		if near != "" || to != "" {
			return result{}, fmt.Errorf("两个位置参数已指定起点与终点")
		}
		near, to = args[0], args[1]
	case 1:
		switch {
		case near != "" && to != "":
			return result{}, fmt.Errorf("路线的起点与终点已指定")
		case to != "":
			near = args[0]
		case near != "" && category == "":
			to = args[0]
		default:
			keyword = args[0]
		}
	}
	if to != "" && near == "" {
		return result{}, fmt.Errorf("路线查询需要 --near 起点或起点位置参数")
	}
	pois, err := loadCampusPOIs()
	if err != nil {
		return result{}, err
	}
	var start campusPOI
	if near != "" {
		start, err = resolveCampusPOI(pois, near, campus)
		if err != nil {
			return result{}, err
		}
	}
	body := object{"state": "ok", "mode": "directory", "official_guide": "数智东南 → 云游东南，或在微信搜索“云游东南”查看校内地图与实际通行路线", "source": "东南大学校园公开资料及 © OpenStreetMap contributors（https://www.openstreetmap.org/copyright）", "distance_note": "距离按 WGS84 参考坐标计算，为直线距离。区域参考点和通行路线会影响实际里程与用时。"}
	if to != "" {
		if category != "" {
			return result{}, fmt.Errorf("--category 仅用于地标搜索或附近设施查询")
		}
		dest, err := resolveCampusPOI(pois, to, campus)
		if err != nil {
			return result{}, err
		}
		d := haversineMeters(start.Lat, start.Lng, dest.Lat, dest.Lng)
		body["route"] = object{"from": newMapPlace(start), "to": newMapPlace(dest), "distance_m": int(math.Round(d)), "walking_minutes": int(math.Ceil(d / 75)), "cycling_minutes": int(math.Ceil(d / 220))}
		return result{body: body}, nil
	}
	if near != "" {
		body["near"] = start
		campus = start.Campus
	}
	places := []mapPlace{}
	key := mapKey(keyword)
	for _, p := range pois {
		if campus != "" && p.Campus != campus || category != "" && p.Category != category || poiMatch(p, key) == 0 {
			continue
		}
		place := newMapPlace(p)
		if near != "" {
			d := int(math.Round(haversineMeters(start.Lat, start.Lng, p.Lat, p.Lng)))
			place.DistanceMeters = &d
		}
		places = append(places, place)
	}
	sort.SliceStable(places, func(i, j int) bool {
		if near != "" {
			return *places[i].DistanceMeters < *places[j].DistanceMeters
		}
		return poiMatch(places[i].campusPOI, key) > poiMatch(places[j].campusPOI, key)
	})
	body["total"] = len(places)
	if len(places) > limit {
		places = places[:limit]
	}
	body["places"] = places
	return result{body: body}, nil
}

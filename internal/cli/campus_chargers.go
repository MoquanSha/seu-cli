package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const chargerLiveSource = "云游东南微信小程序 / 数智东南 → 充电桩"

type campusChargerStatus struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Campus      string   `json:"campus"`
	Lat         *float64 `json:"lat,omitempty"`
	Lng         *float64 `json:"lng,omitempty"`
	Available   *int     `json:"available,omitempty"`
	Total       *int     `json:"total,omitempty"`
	Utilization *float64 `json:"utilization,omitempty"`
}

// The endpoint accepts an array, or an object containing stations, chargers, or
// data. Counts must be explicit so an omitted field never becomes a free socket.
func decodeCampusChargers(body []byte) ([]campusChargerStatus, error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil, errors.New("充电桩实时源返回空内容")
	}
	var rows []campusChargerStatus
	if body[0] == '[' {
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, fmt.Errorf("充电桩实时源 JSON 无效: %w", err)
		}
	} else {
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, fmt.Errorf("充电桩实时源 JSON 无效: %w", err)
		}
		var raw json.RawMessage
		for _, key := range []string{"stations", "chargers", "data"} {
			if value, ok := envelope[key]; ok {
				raw = value
				break
			}
		}
		if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, errors.New("充电桩实时源缺少 stations、chargers 或 data 数组")
		}
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, fmt.Errorf("充电桩实时源站点数组无效: %w", err)
		}
	}
	seen := make(map[string]bool)
	for i := range rows {
		row := &rows[i]
		row.ID, row.Name = strings.TrimSpace(row.ID), strings.TrimSpace(row.Name)
		if row.ID == "" && row.Name == "" {
			return nil, fmt.Errorf("实时源第 %d 项缺少 id 或 name", i+1)
		}
		identity := row.ID
		if identity == "" {
			identity = row.Campus + "/" + row.Name
		}
		if seen[identity] {
			return nil, fmt.Errorf("实时源站点重复: %s", identity)
		}
		seen[identity] = true
		if row.Available == nil || row.Total == nil || *row.Available < 0 || *row.Total < 0 || *row.Available > *row.Total {
			return nil, fmt.Errorf("实时源站点 %s 必须提供有效的 available 和 total 整数", identity)
		}
		if row.Utilization != nil && (*row.Utilization < 0 || *row.Utilization > 1) {
			return nil, fmt.Errorf("实时源站点 %s 的 utilization 必须处于 0 到 1", identity)
		}
		// Occupancy is derived from explicit counts to keep all three fields consistent.
		row.Utilization = nil
		if *row.Total > 0 {
			utilization := float64(*row.Total-*row.Available) / float64(*row.Total)
			row.Utilization = &utilization
		}
		if (row.Lat == nil) != (row.Lng == nil) {
			return nil, fmt.Errorf("实时源站点 %s 的 lat 与 lng 必须同时提供", identity)
		}
		if row.Lat != nil && (math.Abs(*row.Lat) > 90 || math.Abs(*row.Lng) > 180 || (*row.Lat == 0 && *row.Lng == 0)) {
			return nil, fmt.Errorf("实时源站点 %s 坐标无效", identity)
		}
	}
	return rows, nil
}

func fetchCampusChargers(ctx context.Context, endpoint string) ([]campusChargerStatus, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("充电桩实时源必须是有效的 HTTP(S) URL")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 8 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("充电桩实时源请求失败，请检查接口地址与网络")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("充电桩实时源 HTTP 状态 %d", response.StatusCode)
	}
	const maximumBody = 2 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maximumBody+1))
	if err != nil {
		return nil, errors.New("读取充电桩实时源失败")
	}
	if len(body) > maximumBody {
		return nil, errors.New("充电桩实时源超过 2 MiB")
	}
	return decodeCampusChargers(body)
}

func chargerNavigation(lat, lng float64, name string) object {
	amap, baidu := mapLinks(campusPOI{Name: name, Lat: lat, Lng: lng})
	return object{"amap": amap, "baidu": baidu}
}

func chargerDirectoryRows(pois []campusPOI, campus string) []object {
	rows := make([]object, 0)
	for _, poi := range pois {
		if poi.Category != "charger" || (campus != "" && poi.Campus != campus) {
			continue
		}
		rows = append(rows, object{
			"id": poi.ID, "name": poi.Name, "campus": poi.Campus,
			"lat": poi.Lat, "lng": poi.Lng, "region": poi.Name,
			"mode": "directory", "note": poi.Note,
			"operator":           "运营商及收费以现场充电设备与小程序展示为准",
			"live_status_source": chargerLiveSource,
			"navigation":         chargerNavigation(poi.Lat, poi.Lng, poi.Name),
		})
	}
	return rows
}

func chargerLiveRows(statuses []campusChargerStatus, pois []campusPOI, campus string) ([]object, error) {
	rows := make([]object, 0, len(statuses))
	for _, status := range statuses {
		if strings.TrimSpace(status.Campus) != "" {
			normalized, err := normalizeCampus(status.Campus)
			if err != nil {
				return nil, fmt.Errorf("实时源站点 %s 的校区无效", status.ID)
			}
			status.Campus = normalized
		}
		for _, poi := range pois {
			if poi.Category == "charger" && ((status.ID != "" && status.ID == poi.ID) || (status.Name != "" && status.Name == poi.Name && (status.Campus == "" || status.Campus == poi.Campus))) {
				if status.Campus != "" && status.Campus != poi.Campus {
					return nil, fmt.Errorf("实时源站点 %s 的校区与目录冲突", status.ID)
				}
				if status.ID == "" {
					status.ID = poi.ID
				}
				if status.Name == "" {
					status.Name = poi.Name
				}
				if status.Campus == "" {
					status.Campus = poi.Campus
				}
				if status.Lat == nil {
					lat, lng := poi.Lat, poi.Lng
					status.Lat, status.Lng = &lat, &lng
				}
				break
			}
		}
		if campus != "" && status.Campus != campus {
			continue
		}
		row := object{
			"id": status.ID, "name": status.Name, "campus": status.Campus,
			"mode": "live", "available": *status.Available, "total": *status.Total,
			"utilization": status.Utilization,
		}
		if status.Lat != nil {
			row["lat"], row["lng"] = *status.Lat, *status.Lng
			row["navigation"] = chargerNavigation(*status.Lat, *status.Lng, status.Name)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func sortChargersNear(rows []object, origin campusPOI) {
	for _, row := range rows {
		lat, latOK := row["lat"].(float64)
		lng, lngOK := row["lng"].(float64)
		if !latOK || !lngOK {
			continue
		}
		distance := haversineMeters(origin.Lat, origin.Lng, lat, lng)
		row["distance_m"] = distance
		row["walk_minutes"] = distance / 75
		row["distance_type"] = "straight_line"
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, aOK := rows[i]["distance_m"].(float64)
		b, bOK := rows[j]["distance_m"].(float64)
		return aOK && (!bOK || a < b)
	})
}

func addCampusChargers(group *cobra.Command, commands *registry) {
	command := &cobra.Command{Use: "chargers", Short: "查询三校区充电棚目录或自定义接口实时空桩", Args: cobra.NoArgs}
	var campus, near, endpoint string
	var limit, alertMin int
	command.Flags().StringVar(&campus, "campus", "", "校区，支持九龙湖、四牌楼、丁家桥及其简称")
	command.Flags().StringVar(&near, "near", "", "按附近地标的直线距离排序")
	command.Flags().StringVar(&endpoint, "endpoint", "", "实时 JSON 接口，默认读取 SEU_CLI_CHARGER_API")
	command.Flags().IntVar(&alertMin, "alert-min", 0, "空桩数达到该值时触发提醒")
	command.Flags().IntVar(&limit, "limit", 20, "最多返回的点位数")
	command.PreRunE = func(_ *cobra.Command, _ []string) error {
		if limit < 1 || alertMin < 0 {
			return errors.New("--limit 必须大于 0，--alert-min 必须为非负整数")
		}
		var err error
		campus, err = normalizeCampus(campus)
		return err
	}
	commands.add(group, command, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		near = strings.TrimSpace(near)
		pois, err := loadCampusPOIs()
		if err != nil {
			return result{}, err
		}
		var origin campusPOI
		if strings.TrimSpace(near) != "" {
			origin, err = resolveCampusPOI(pois, near, campus)
			if err != nil {
				return result{}, err
			}
		}
		rows := chargerDirectoryRows(pois, campus)
		report := object{
			"state": "ok", "mode": "directory_only", "stations": rows,
			"live_status_source": chargerLiveSource,
			"note":               "目录坐标为近似点位，现场位置以标识为准。距离为直线估算，实际步行路线可能更长。实时空桩数请通过标注入口查看。",
		}
		if !cmd.Flags().Changed("endpoint") {
			endpoint = os.Getenv("SEU_CLI_CHARGER_API")
		}
		endpoint = strings.TrimSpace(endpoint)
		if endpoint != "" {
			statuses, fetchErr := fetchCampusChargers(cmd.Context(), endpoint)
			if fetchErr == nil {
				rows, fetchErr = chargerLiveRows(statuses, pois, campus)
			}
			if fetchErr != nil {
				rows = chargerDirectoryRows(pois, campus)
				report["live_error"] = fetchErr.Error()
			} else {
				report["mode"] = "live"
				report["live_status_source"] = endpoint
				report["fetched_at"] = time.Now().UTC().Format(time.RFC3339)
				for _, row := range rows {
					row["source"] = endpoint
				}
			}
		}
		if near != "" {
			sortChargersNear(rows, origin)
			report["near"] = object{"id": origin.ID, "name": origin.Name, "campus": origin.Campus}
		}
		if cmd.Flags().Changed("alert-min") {
			report["alert_min"] = alertMin
			report["alert_condition"] = "available >= alert_min"
			report["alert_triggered"] = nil
			recommendations := make([]object, 0)
			if report["mode"] == "live" {
				for _, row := range rows {
					if row["available"].(int) >= alertMin {
						recommendations = append(recommendations, row)
					}
				}
				report["alert_triggered"] = len(recommendations) > 0
			}
			report["recommendations"] = recommendations
		}
		report["total_count"] = len(rows)
		if len(rows) > limit {
			rows = rows[:limit]
		}
		report["stations"], report["count"] = rows, len(rows)
		return result{body: report}, nil
	})
}

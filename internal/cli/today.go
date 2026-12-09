package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"github.com/xiaoan17/seu-cli/internal/notice"
)

func shanghaiNow() time.Time {
	loc, err := shanghaiLocation()
	if err != nil || loc == nil {
		return time.Now()
	}
	return time.Now().In(loc)
}

func addToday(root *cobra.Command, commands *registry) {
	var offline bool
	var campus, near, dateRaw, timetableFile string
	cmd := &cobra.Command{
		Use:   "today",
		Short: "一站式今日校园简报（今日课表、附近充电桩、通知讲座与桌面消息）",
		Args:  cobra.NoArgs,
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "仅汇总本地与离线数据（<300ms，不触发浏览器或网络）")
	cmd.Flags().StringVar(&campus, "campus", "", "校区（九龙湖|四牌楼|丁家桥，默认读取 config）")
	cmd.Flags().StringVar(&near, "near", "", "常用地标/宿舍（如 桃园，默认读取 config）")
	cmd.Flags().StringVar(&dateRaw, "date", "", "目标日期（YYYY-MM-DD 或 today/tomorrow/+Nd）")
	cmd.Flags().StringVar(&timetableFile, "timetable-file", "", "可选本地课表 JSON 路径")
	cmd.PreRunE = func(_ *cobra.Command, _ []string) error {
		if strings.TrimSpace(dateRaw) != "" {
			if _, err := resolveRelativeDate(dateRaw, shanghaiNow()); err != nil {
				return err
			}
		}
		return nil
	}
	commands.add(root, cmd, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		cfg := loadUserConfig()
		resolvedCampus := normalizeCampusName(campus)
		if resolvedCampus == "" {
			resolvedCampus = normalizeCampusName(cfg.Campus)
		}
		if resolvedCampus == "" {
			resolvedCampus = "九龙湖"
		}
		resolvedNear := strings.TrimSpace(near)
		if resolvedNear == "" {
			resolvedNear = strings.TrimSpace(cfg.Dorm)
		}
		if resolvedNear == "" {
			resolvedNear = "桃园"
		}
		now := shanghaiNow()
		targetDate, err := resolveRelativeDate(dateRaw, now)
		if err != nil {
			return result{}, err
		}
		parsedDate, _ := time.Parse("2006-01-02", targetDate)
		weekday := int(parsedDate.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		weekdayNames := []string{"", "周一", "周二", "周三", "周四", "周五", "周六", "周日"}

		sections := map[string]object{}
		var mu sync.Mutex
		setSection := func(key string, val object) {
			mu.Lock()
			sections[key] = val
			mu.Unlock()
		}

		// 1. Offline: timetable cache
		ttCourses, ttStatus, ttSummary := todayTimetableSection(timetableFile, weekday)
		setSection("timetable", object{"status": ttStatus, "summary": ttSummary, "courses": ttCourses})

		// 2. Offline: nearby EV chargers (top 3)
		if pois, err := loadCampusPOIs(); err == nil {
			rows := chargerDirectoryRows(pois, resolvedCampus)
			if origin, err := resolveCampusPOI(pois, resolvedNear, resolvedCampus); err == nil {
				sortChargersNear(rows, origin)
			}
			if len(rows) > 3 {
				rows = rows[:3]
			}
			setSection("chargers", object{
				"status":   "ok",
				"mode":     "directory_only",
				"summary":  fmt.Sprintf("%s 附近 %d 处充电棚", resolvedNear, len(rows)),
				"stations": rows,
			})
		}

		// 3. Offline: cached local notices/lectures
		noticeItems, nSummary := todayLocalNoticesSection(5)
		setSection("notices", object{"status": "ok", "summary": nSummary, "items": noticeItems})

		partial := false
		if !offline {
			var wg sync.WaitGroup
			// 4. Online/local client: desktop messages (fast process check on Windows!)
			wg.Add(1)
			go func() {
				defer wg.Done()
				sec := todayMessagesSection(cmd.Context())
				setSection("messages", sec)
				if st, _ := sec["status"].(string); st != "ok" && st != "client_not_running" && st != "unsupported_platform" {
					mu.Lock()
					partial = true
					mu.Unlock()
				}
			}()
			// 5. Online: browser backend readiness snapshot (fast, zero browser spawn)
			wg.Add(1)
			go func() {
				defer wg.Done()
				rep := browserBackendReport()
				setSection("session_env", object{
					"status":  "ok",
					"summary": fmt.Sprintf("backend=%v", rep["active"]),
					"backend": rep,
				})
			}()
			wg.Wait()
		}

		state := "ok"
		if partial {
			state = "partial"
		}
		return result{body: object{
			"state":    state,
			"offline":  offline,
			"date":     targetDate,
			"weekday":  weekdayNames[weekday],
			"campus":   resolvedCampus,
			"near":     resolvedNear,
			"sections": sections,
		}}, nil
	})
}

func todayTimetableSection(timetableFile string, weekday int) ([]object, string, string) {
	p := strings.TrimSpace(timetableFile)
	if p == "" {
		if home, err := currentHomeDir(); err == nil && home != "" {
			candidate := filepath.Join(home, ".seu-cli", "timetable-cache.json")
			if _, err := os.Stat(candidate); err == nil {
				p = candidate
			}
		}
	}
	if p == "" {
		return []object{}, "no_cache", "未找到本地课表缓存（可先运行 seu-cli academic timetable）"
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return []object{}, "unreadable", "课表缓存读取失败"
	}
	var doc struct {
		Courses []map[string]any `json:"courses"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return []object{}, "unreadable", "课表缓存格式无效"
	}
	todayCourses := []object{}
	for _, c := range doc.Courses {
		if w, ok := c["weekday"].(float64); ok && int(w) == weekday {
			todayCourses = append(todayCourses, object(c))
		}
	}
	return todayCourses, "ok", fmt.Sprintf("今日共 %d 门课", len(todayCourses))
}

func todayLocalNoticesSection(limit int) ([]object, string) {
	st, err := notice.Open(notice.StateDir()).Load()
	if err != nil || len(st.Items) == 0 {
		return []object{}, "暂无本地通知缓存（可运行 seu-cli notices sync）"
	}
	out := make([]object, 0, limit)
	for _, item := range st.Items {
		out = append(out, object{"title": item.Title, "date": item.Date, "category": item.Category, "url": item.URL})
		if len(out) >= limit {
			break
		}
	}
	return out, fmt.Sprintf("本地缓存最新 %d 条通知/讲座", len(out))
}

func todayMessagesSection(ctx context.Context) object {
	if runtime.GOOS == "windows" && !campusClientRunning() {
		return object{"status": "client_not_running", "summary": "数智东南桌面端未运行"}
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	report, err := readCampusView(cctx, "messages")
	if err != nil {
		if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
			return object{"status": "unsupported_platform", "summary": "当前平台不支持读取桌面客户端"}
		}
		return object{"status": "unavailable", "summary": err.Error()}
	}
	return object{"status": "ok", "summary": "已读取桌面端消息", "data": report}
}

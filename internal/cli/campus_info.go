package cli

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

//go:embed browser/campus_info.js
var readCampusInfo string

const campusCalendarCacheTTL = 7 * 24 * time.Hour

// replyFieldMissing treats an absent, null, empty string, empty array and empty
// object alike: a raw "[]" is two bytes long, so a length check would accept it.
func replyFieldMissing(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}

var academicYearPattern = regexp.MustCompile(`^(\d{4})-(\d{4})$`)

func validAcademicYear(raw string) error {
	match := academicYearPattern.FindStringSubmatch(raw)
	if match == nil {
		return errors.New("--year 必须形如 2026-2027。")
	}
	first, _ := strconv.Atoi(match[1])
	second, _ := strconv.Atoi(match[2])
	if second != first+1 {
		return errors.New("--year 的两个年份必须相邻，例如 2026-2027。")
	}
	return nil
}

func addCampusInfo(root *cobra.Command, commands *registry) {
	group := &cobra.Command{
		Use: "campus", Short: "只读查询校园公开信息",
		Args: cobra.NoArgs, RunE: requireCommand,
	}
	root.AddCommand(group)
	addCampusMessages(group, commands)
	addCampusGuide(group, commands)
	addCampusDorm(group, commands)

	calendar := &cobra.Command{Use: "calendar", Short: "查询教务处公开校历及其附件", Args: cobra.NoArgs}
	var year string
	var refresh bool
	calendar.Flags().StringVar(&year, "year", "", "学年，例如 2026-2027；省略时读取当前校历页")
	calendar.Flags().BoolVar(&refresh, "refresh", false, "跳过本地缓存并强制重新获取最新数据")
	calendar.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if !cmd.Flags().Changed("year") {
			return nil
		}
		return validAcademicYear(year)
	}
	commands.add(group, calendar, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		cacheKey := "calendar|" + strings.TrimSpace(year)
		extraBypass := campusCalendarBaseURL != defaultCampusCalendarOrigin
		if !refresh {
			if cached, ok := readResponseCache(cacheKey, campusCalendarCacheTTL, extraBypass); ok {
				return result{body: cached}, nil
			}
		}
		if callBrowserHook == nil || campusCalendarBaseURL != defaultCampusCalendarOrigin {
			res := fetchCampusCalendarHTTP(cmd.Context(), year)
			if res.code == 0 {
				writeResponseCache(cacheKey, asCacheObject(res.body), extraBypass)
			}
			return res, nil
		}
		reply, err := callBrowser(cmd.Context(), campusBrowser+readCampusInfo,
			object{"year": year}, 90*time.Second)
		if err != nil {
			return result{}, err
		}
		var newSpace bool
		_ = json.Unmarshal(reply["new_space"], &newSpace)
		delete(reply, "new_space")
		// 公开页面不需要账号：无论成功与否都收掉本次任务空间。
		if newSpace {
			finishLookup(cmd.Context(), reply)
		}
		if reply.state() != "ok" {
			return reply.result("ok"), nil
		}
		for _, field := range []string{"title", "year", "source", "attachments"} {
			if replyFieldMissing(reply[field]) {
				return result{}, fmt.Errorf("校历结果无法核验。")
			}
		}
		res := reply.result("ok")
		if res.code == 0 {
			writeResponseCache(cacheKey, asCacheObject(res.body), extraBypass)
		}
		return res, nil
	})

	shuttle := &cobra.Command{Use: "shuttle", Short: "给出接驳车官方实时入口和可核对的公告来源", Args: cobra.NoArgs}
	commands.add(group, shuttle, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		return result{body: object{
			"state": "ok",
			"live_entry": object{
				"kind": "live",
				"name": "数智东南 → 云游东南 → 接驳车",
				"note": "实时到站信息以该官方入口显示为准；本命令不提供时刻表或预计到站时间。",
			},
			"public_sources": []object{
				{"kind": "notice", "name": "迎新网接驳车公告", "url": "https://yingxin.seu.edu.cn/27756/list.htm"},
				{"kind": "notice", "name": "总务处公告", "url": "https://zwc.seu.edu.cn/_s77/60882/listm.psp"},
			},
		}}, nil
	})
}

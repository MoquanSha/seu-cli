package cli

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

func normalizeCampusName(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	switch key {
	case "":
		return ""
	case "九龙湖", "九龙湖校区", "jlh", "jiulonghu":
		return "九龙湖"
	case "四牌楼", "四牌楼校区", "spl", "sipailou":
		return "四牌楼"
	case "丁家桥", "丁家桥校区", "djq", "dingjiaqiao":
		return "丁家桥"
	default:
		return strings.TrimSpace(raw)
	}
}

func resolveRelativeDate(raw string, now time.Time) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return now.Format("2006-01-02"), nil
	}
	lower := strings.ToLower(s)
	switch lower {
	case "today", "今天", "今日":
		return now.Format("2006-01-02"), nil
	case "tomorrow", "明天", "明日":
		return now.AddDate(0, 0, 1).Format("2006-01-02"), nil
	case "yesterday", "昨天", "昨日":
		return now.AddDate(0, 0, -1).Format("2006-01-02"), nil
	}
	if (strings.HasPrefix(lower, "+") || strings.HasPrefix(lower, "-")) && strings.HasSuffix(lower, "d") {
		n, err := strconv.Atoi(lower[:len(lower)-1])
		if err != nil {
			return "", errors.New("相对日期格式应为 +Nd 或 -Nd，例如 +1d。")
		}
		return now.AddDate(0, 0, n).Format("2006-01-02"), nil
	}
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return "", errors.New("日期格式应为 YYYY-MM-DD，或 today / tomorrow / +Nd。")
	}
	return s, nil
}

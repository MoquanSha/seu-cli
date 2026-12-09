package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

type campusConversation struct {
	Title    string `json:"title"`
	Preview  string `json:"preview"`
	Time     string `json:"time"`
	Category string `json:"category"`
}

func campusText(value any) string { text, _ := value.(string); return text }

func classifyCampusConversation(title string) string {
	lower := strings.ToLower(strings.TrimSpace(title))
	switch {
	case lower == "消息中心" || strings.Contains(lower, "消息中心"):
		return "notice_center"
	case strings.Contains(lower, "文件传输助手") || strings.Contains(lower, "文件助手"):
		return "file_helper"
	case strings.Contains(lower, "机器人") || strings.Contains(lower, "助手") || strings.Contains(lower, "服务号"):
		return "bot"
	case strings.Contains(lower, "课程") || strings.Contains(lower, "教学") || strings.Contains(lower, "老师") || strings.Contains(lower, "教师") || strings.Contains(lower, "班级") || strings.Contains(title, "群"):
		return "course_group"
	default:
		return "direct_or_group"
	}
}

func classifyCampusMessage(title, preview string) string {
	category := classifyCampusConversation(title)
	if category != "direct_or_group" {
		return category
	}
	for _, marker := range []string{"作业", "考试", "课程", "上课", "选课", "课堂", "教学"} {
		if strings.Contains(preview, marker) {
			return "course_group"
		}
	}
	return category
}

func matchesCampusFilter(values []string, query string) bool {
	if strings.TrimSpace(query) == "" {
		return true
	}
	var terms []string
	for _, term := range strings.Split(query, "|") {
		if term = strings.TrimSpace(term); term != "" {
			terms = append(terms, strings.ToLower(term))
		}
	}
	if len(terms) == 0 {
		return true
	}
	text := strings.ToLower(strings.Join(values, "\n"))
	for _, term := range terms {
		if strings.Contains(text, term) {
			return true
		}
	}
	return false
}

func campusArray(raw any) []any { values, _ := raw.([]any); return values }

func filteredCampusMessages(report object, filter string, courseOnly, noticesOnly bool, limit int) object {
	conversations := make([]campusConversation, 0)
	for _, item := range campusArray(report["conversations"]) {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		entry := campusConversation{Title: campusText(row["title"]), Preview: campusText(row["preview"]), Time: campusText(row["time"])}
		entry.Category = classifyCampusMessage(entry.Title, entry.Preview)
		if courseOnly && entry.Category != "course_group" {
			continue
		}
		if noticesOnly && entry.Category != "notice_center" {
			continue
		}
		if !matchesCampusFilter([]string{entry.Title, entry.Preview, entry.Time}, filter) {
			continue
		}
		conversations = append(conversations, entry)
	}
	notices := make([]any, 0)
	for _, item := range campusArray(report["notices"]) {
		if courseOnly {
			break
		}
		text := campusText(item)
		if row, ok := item.(map[string]any); ok {
			text = campusText(row["title"])
		}
		if matchesCampusFilter([]string{text}, filter) {
			notices = append(notices, item)
		}
	}
	if limit > 0 && len(conversations) > limit {
		conversations = conversations[:limit]
	}
	if limit > 0 && len(notices) > limit {
		notices = notices[:limit]
	}
	out := object{"state": "ok", "view": "消息", "conversations": conversations, "notices": notices, "count": len(conversations) + len(notices)}
	for _, key := range []string{"app", "version", "build"} {
		if v, exists := report[key]; exists {
			out[key] = v
		}
	}
	return out
}

func campusRead(ctx context.Context, action string) (object, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	report, err := readCampusView(ctx, action)
	if err != nil {
		return nil, err
	}
	return report, nil
}

func addCampusMessages(group *cobra.Command, commands *registry) {
	messages := &cobra.Command{Use: "messages", Short: "只读读取数智东南消息会话与消息中心推送", Args: cobra.NoArgs}
	var filter string
	var courseOnly, noticesOnly bool
	var limit int
	messages.Flags().StringVar(&filter, "filter", "", "按关键词过滤，多个关键词用 | 分隔")
	messages.Flags().BoolVar(&courseOnly, "course-only", false, "只显示课程群与老师消息")
	messages.Flags().BoolVar(&noticesOnly, "notices-only", false, "只显示消息中心推送")
	messages.Flags().IntVar(&limit, "limit", 50, "最多返回的每类条目数，0 表示不限制")
	messages.PreRunE = func(_ *cobra.Command, _ []string) error {
		if limit < 0 {
			return fmt.Errorf("--limit 必须是非负整数")
		}
		if courseOnly && noticesOnly {
			return fmt.Errorf("--course-only 与 --notices-only 不能同时使用")
		}
		return nil
	}
	commands.add(group, messages, "local_client", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		report, err := campusRead(cmd.Context(), "messages")
		if err != nil {
			return result{}, err
		}
		if report["state"] != "ok" {
			return result{body: report, code: 1}, nil
		}
		return result{body: filteredCampusMessages(report, filter, courseOnly, noticesOnly, limit)}, nil
	})
	schedule := &cobra.Command{Use: "schedule", Short: "只读读取数智东南日程年月与可见事件", Args: cobra.NoArgs}
	commands.add(group, schedule, "local_client", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		report, err := campusRead(cmd.Context(), "schedule")
		if err != nil {
			return result{}, err
		}
		if report["state"] != "ok" {
			return result{body: report, code: 1}, nil
		}
		return result{body: report}, nil
	})
}

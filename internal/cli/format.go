package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
)

func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func emitTTYProgress(w io.Writer, msg string) {
	if !isTerminalWriter(w) || strings.TrimSpace(msg) == "" {
		return
	}
	_, _ = fmt.Fprintf(w, "\r%s\n", msg)
}

func validateFormatFlag(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "auto", "human", "json", "compact":
		return nil
	default:
		return errors.New("--format 只能是 auto、human、json 或 compact。")
	}
}

func resolveOutputFormat(flagValue string, flagChanged bool, w io.Writer) string {
	mode := strings.ToLower(strings.TrimSpace(flagValue))
	if !flagChanged {
		if env := strings.ToLower(strings.TrimSpace(os.Getenv("SEU_CLI_FORMAT"))); env != "" && validateFormatFlag(env) == nil {
			mode = env
		} else if cfg := loadUserConfig(); cfg.Format != "" && validateFormatFlag(cfg.Format) == nil {
			mode = cfg.Format
		}
	}
	if mode == "" || mode == "auto" {
		if isTerminalWriter(w) {
			return "human"
		}
		return "json"
	}
	return mode
}

func writeCompactJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

func writeFormatted(w io.Writer, mode string, value any) error {
	switch mode {
	case "compact":
		return writeCompactJSON(w, value)
	case "human":
		return writeHuman(w, value)
	default:
		return writeJSON(w, value)
	}
}

func writeHuman(w io.Writer, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return writeJSON(w, value)
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return writeJSON(w, value)
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	state, _ := m["state"].(string)
	if state != "" {
		fmt.Fprintf(tw, "状态:\t%s\n", state)
	}
	if msg, _ := m["message"].(string); msg != "" {
		fmt.Fprintf(tw, "说明:\t%s\n", msg)
	}
	if hint, _ := m["hint"].(string); hint != "" {
		fmt.Fprintf(tw, "提示:\t%s\n", hint)
	}
	if nextCmd := humanNextCommand(state); nextCmd != "" {
		fmt.Fprintf(tw, "下一步:\t%s\n", nextCmd)
	}
	switch {
	case m["resources"] != nil:
		renderTableFromMaps(tw, m["resources"], []string{"name", "type", "capacity", "department", "available_number"}, []string{"场馆", "类型", "容量", "所属部门", "可约数"})
	case m["slots"] != nil:
		renderTableFromMaps(tw, m["slots"], []string{"start", "end", "can_appointment_number_desc"}, []string{"开始", "结束", "余量"})
	case m["appointments"] != nil:
		renderTableFromMaps(tw, m["appointments"], []string{"id", "resource", "appointment_date_text", "start", "end", "state"}, []string{"预约ID", "场馆", "日期", "开始", "结束", "状态"})
	case m["courses"] != nil:
		renderTableFromMaps(tw, m["courses"], []string{"course_name", "teacher", "location", "weekday", "weeks_text"}, []string{"课程", "教师", "地点", "星期", "周次"})
	case m["exams"] != nil:
		renderTableFromMaps(tw, m["exams"], []string{"course_name", "date", "time", "location", "seat"}, []string{"课程", "日期", "时间", "地点", "座位"})
	case m["services"] != nil:
		renderTableFromMaps(tw, m["services"], []string{"name", "category", "cli"}, []string{"服务", "分类", "命令"})
	case m["items"] != nil:
		renderTableFromMaps(tw, m["items"], []string{"name", "phone", "note"}, []string{"条目", "电话", "说明"})
	case m["modules"] != nil:
		renderTableFromMaps(tw, m["modules"], []string{"name", "guidance"}, []string{"模块", "说明"})
	case m["sections"] != nil:
		if secs, ok := m["sections"].(map[string]any); ok {
			keys := make([]string, 0, len(secs))
			for k := range secs {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			fmt.Fprintf(tw, "\n模块\t状态\t摘要\n")
			for _, k := range keys {
				sec, _ := secs[k].(map[string]any)
				st, _ := sec["status"].(string)
				sum, _ := sec["summary"].(string)
				fmt.Fprintf(tw, "%s\t%s\t%s\n", k, st, sum)
			}
		}
	default:
		keys := make([]string, 0, len(m))
		for k := range m {
			if k == "state" || k == "message" || k == "hint" {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := m[k]
			switch tv := v.(type) {
			case string, float64, bool:
				fmt.Fprintf(tw, "%s:\t%v\n", k, tv)
			default:
				b, _ := json.Marshal(tv)
				s := string(b)
				if len(s) > 120 {
					s = s[:117] + "..."
				}
				fmt.Fprintf(tw, "%s:\t%s\n", k, s)
			}
		}
	}
	return tw.Flush()
}

func renderTableFromMaps(tw *tabwriter.Writer, raw any, cols, headers []string) {
	rows, ok := raw.([]any)
	if !ok || len(rows) == 0 {
		return
	}
	fmt.Fprintln(tw)
	fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			continue
		}
		vals := make([]string, len(cols))
		for i, c := range cols {
			if v, exists := row[c]; exists && v != nil {
				vals[i] = fmt.Sprint(v)
			} else {
				vals[i] = "-"
			}
		}
		fmt.Fprintln(tw, strings.Join(vals, "\t"))
	}
}

func humanNextCommand(state string) string {
	switch state {
	case "login_required", "login_pending":
		return "seu-cli login"
	case "credential_missing", "credential_unreadable":
		return "seu-cli auth setup"
	case "client_not_running":
		return "请先打开数智东南桌面客户端，再重新执行命令"
	case "slot_conflict":
		return "请改选 nearest_free_slots 中的空闲时段"
	default:
		return ""
	}
}

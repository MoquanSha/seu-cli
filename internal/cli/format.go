package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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

// runeDisplayWidth returns terminal cell width (0 for combining, 2 for East Asian Wide/Fullwidth/Emoji, 1 otherwise).
func runeDisplayWidth(r rune) int {
	if r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	return (r >= 0x1100 && r <= 0x115F) ||
		r == 0x2329 || r == 0x232A ||
		(r >= 0x2E80 && r <= 0x303E) ||
		(r >= 0x3040 && r <= 0xA4CF) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE19) ||
		(r >= 0xFE30 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1FAFF) ||
		(r >= 0x20000 && r <= 0x2FFFD) ||
		(r >= 0x30000 && r <= 0x3FFFD)
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeDisplayWidth(r)
	}
	return w
}

// truncateDisplayWidth safely truncates a string by terminal display width on rune boundaries.
// It never slices in the middle of a multi-byte UTF-8 sequence.
func truncateDisplayWidth(s string, maxWidth int) string {
	if maxWidth <= 0 || displayWidth(s) <= maxWidth {
		return s
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	ellipsis := "..."
	limit := maxWidth - 3
	if maxWidth <= 3 {
		ellipsis = ""
		limit = maxWidth
	}
	var b strings.Builder
	width := 0
	for _, r := range s {
		rw := runeDisplayWidth(r)
		if width+rw > limit {
			break
		}
		b.WriteRune(r)
		width += rw
	}
	b.WriteString(ellipsis)
	return b.String()
}

func padRightWidth(s string, target int) string {
	w := displayWidth(s)
	if w >= target {
		return s
	}
	return s + strings.Repeat(" ", target-w)
}

func sanitizeCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.TrimSpace(s)
}

func renderAlignedTable(w io.Writer, headers []string, rows [][]string) {
	if len(headers) == 0 {
		return
	}
	cols := len(headers)
	widths := make([]int, cols)
	for i, h := range headers {
		widths[i] = displayWidth(h)
	}
	cleanRows := make([][]string, len(rows))
	for rIdx, row := range rows {
		clean := make([]string, cols)
		for i := 0; i < cols; i++ {
			val := "-"
			if i < len(row) && strings.TrimSpace(row[i]) != "" {
				val = sanitizeCell(row[i])
			}
			clean[i] = val
			if cw := displayWidth(val); cw > widths[i] {
				widths[i] = cw
			}
		}
		cleanRows[rIdx] = clean
	}
	printRow := func(cells []string) {
		var b strings.Builder
		for i, c := range cells {
			if i > 0 {
				b.WriteString("  ")
			}
			if i == cols-1 {
				b.WriteString(c)
			} else {
				b.WriteString(padRightWidth(c, widths[i]))
			}
		}
		fmt.Fprintln(w, b.String())
	}
	fmt.Fprintln(w)
	printRow(headers)
	for _, r := range cleanRows {
		printRow(r)
	}
}

func renderKV(w io.Writer, pairs [][2]string) {
	if len(pairs) == 0 {
		return
	}
	maxW := 0
	for _, p := range pairs {
		if lw := displayWidth(p[0] + ":"); lw > maxW {
			maxW = lw
		}
	}
	for _, p := range pairs {
		label := padRightWidth(p[0]+":", maxW)
		fmt.Fprintf(w, "%s  %s\n", label, p[1])
	}
}

func strVal(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch tv := v.(type) {
			case string:
				if strings.TrimSpace(tv) != "" {
					return strings.TrimSpace(tv)
				}
			case float64:
				if tv == float64(int64(tv)) {
					return strconv.FormatInt(int64(tv), 10)
				}
				return strconv.FormatFloat(tv, 'f', -1, 64)
			case bool:
				if tv {
					return "是"
				}
				return "否"
			}
		}
	}
	return ""
}

func joinStringSlice(v any, sep string) string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(arr))
	for _, item := range arr {
		if s := strings.TrimSpace(fmt.Sprint(item)); s != "" && s != "<nil>" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, sep)
}

func formatValueUnit(v any) string {
	if v == nil {
		return "-"
	}
	if m, ok := v.(map[string]any); ok {
		val := strVal(m, "amount", "value", "text")
		unit := strVal(m, "unit")
		if val != "" && unit != "" {
			return val + " " + unit
		}
		if val != "" {
			return val
		}
		if raw := strVal(m, "raw"); raw != "" {
			return raw
		}
	}
	return sanitizeCell(fmt.Sprint(v))
}

func weekdayLabel(v any) string {
	switch tv := v.(type) {
	case float64:
		names := []string{"", "周一", "周二", "周三", "周四", "周五", "周六", "周日"}
		idx := int(tv)
		if idx >= 1 && idx <= 7 {
			return names[idx]
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(tv)); err == nil {
			return weekdayLabel(float64(n))
		}
		if strings.TrimSpace(tv) != "" {
			return strings.TrimSpace(tv)
		}
	}
	return "-"
}

func formatSportsAppointmentState(row map[string]any) string {
	if lbl := strVal(row, "appointment_state_label"); lbl != "" {
		return lbl
	}
	if v, ok := row["appointment_state"].(float64); ok {
		switch int(v) {
		case 0:
			return "待开始/未签到"
		case 1:
			return "已预约"
		case 2:
			return "已签到/进行中"
		case 3:
			return "已完成"
		case 4:
			return "已取消"
		case 5:
			return "已爽约/逾期"
		default:
			return fmt.Sprintf("状态(%d)", int(v))
		}
	}
	if audit := strVal(row, "audit_status"); audit != "" {
		return audit
	}
	if st := strVal(row, "state"); st != "" {
		return st
	}
	return "-"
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

	var headerPairs [][2]string
	state, _ := m["state"].(string)
	if state != "" {
		headerPairs = append(headerPairs, [2]string{"状态", state})
	}
	if msg, _ := m["message"].(string); msg != "" {
		headerPairs = append(headerPairs, [2]string{"说明", msg})
	}
	if hint, _ := m["hint"].(string); hint != "" {
		headerPairs = append(headerPairs, [2]string{"提示", hint})
	}
	if nextCmd := humanNextCommand(state); nextCmd != "" {
		headerPairs = append(headerPairs, [2]string{"下一步", nextCmd})
	}
	renderKV(w, headerPairs)

	switch {
	case m["booking_preview"] != nil:
		renderBookingPreviewHuman(w, m)
	case m["ego_browser"] != nil && m["seu_campus"] != nil:
		renderDoctorHuman(w, m)
	case m["commands"] != nil || m["parameters"] != nil:
		renderSchemaHuman(w, m)
	case isUndergradGradesBody(m):
		renderUndergradGradesHuman(w, m)
	case m["degree_courses"] != nil || m["non_degree_courses"] != nil:
		renderGradGradesHuman(w, m)
	case m["courses"] != nil:
		renderTimetableHuman(w, m)
	case m["exams"] != nil:
		renderExamsHuman(w, m)
	case m["resources"] != nil:
		renderSportsResourcesHuman(w, m)
	case m["slots"] != nil:
		renderSportsSlotsHuman(w, m)
	case m["appointments"] != nil:
		renderSportsAppointmentsHuman(w, m)
	case m["groups"] != nil:
		renderNoticesDigestHuman(w, m)
	case m["sources"] != nil && m["items"] == nil && m["scope"] != "official_entry_guide":
		renderNoticesSourcesHuman(w, m)
	case isNoticesListBody(m):
		renderNoticesItemsHuman(w, m)
	case isCampusGuideBody(m):
		renderCampusGuideHuman(w, m)
	case m["attachments"] != nil:
		renderCampusCalendarHuman(w, m)
	case m["electricity"] != nil && m["housing"] != nil:
		renderCampusDormHuman(w, m)
	case m["live_entry"] != nil || m["public_sources"] != nil:
		renderCampusShuttleHuman(w, m)
	case m["conversations"] != nil || m["notifications"] != nil || m["events"] != nil || m["bundle_id"] != nil:
		renderCampusDesktopHuman(w, m)
	case m["scope"] == "registered_services" || m["scope"] == "visible_workbench" || m["scope"] == "service_survey":
		renderServicesOrCatalogHuman(w, m)
	case isStringSlice(m["services"]):
		renderPortalAppsHuman(w, m)
	case m["accounts"] != nil:
		renderBalanceHuman(w, m)
	case m["used_traffic"] != nil || m["billing_method"] != nil || (m["records"] != nil && m["pagination"] != nil):
		renderNetworkHuman(w, m)
	case m["steps"] != nil && m["recharge_entry"] != nil:
		renderRechargeGuideHuman(w, m)
	case m["card_balance"] != nil || (m["methods"] != nil && m["bank_card_bound"] != nil):
		renderRechargeStatusHuman(w, m)
	case m["threshold"] != nil && m["below_threshold"] != nil:
		renderRechargeAlertHuman(w, m)
	case m["due"] != nil || m["paid"] != nil || m["tickets"] != nil || m["table"] != nil:
		renderFinanceHuman(w, m)
	case m["campus_activities"] != nil || m["lists"] != nil:
		renderActivitiesHuman(w, m)
	case m["sections"] != nil:
		renderTodayHuman(w, m)
	case m["scope"] == "official_entry_guide" || m["modules"] != nil:
		renderOfficialGuideHuman(w, m)
	case m["where"] != nil:
		renderSessionHuman(w, m)
	case m["items"] != nil:
		renderGenericItemsHuman(w, m)
	default:
		renderFallbackHuman(w, m)
	}
	return nil
}

func isStringSlice(v any) bool {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return false
	}
	_, isStr := arr[0].(string)
	return isStr
}

func isUndergradGradesBody(m map[string]any) bool {
	if m["courses"] == nil {
		return false
	}
	if m["credit_summary"] != nil || m["service"] == "本科成绩" {
		return true
	}
	if arr, ok := m["courses"].([]any); ok && len(arr) > 0 {
		if row, ok := arr[0].(map[string]any); ok {
			if _, hasScore := row["score"]; hasScore {
				return true
			}
			if _, hasCredits := row["credits"]; hasCredits {
				return true
			}
		}
	}
	return false
}

func isNoticesListBody(m map[string]any) bool {
	if m["items"] == nil {
		return false
	}
	if m["sources"] != nil || m["stored_count"] != nil || m["synced_at"] != nil || m["errors"] != nil {
		return true
	}
	if arr, ok := m["items"].([]any); ok && len(arr) > 0 {
		if row, ok := arr[0].(map[string]any); ok {
			if _, hasTitle := row["title"]; hasTitle {
				if _, hasPhone := row["phone"]; !hasPhone {
					if _, hasSource := row["source_name"]; hasSource {
						return true
					}
					if _, hasSource := row["source"]; hasSource {
						return true
					}
					if _, hasDate := row["date"]; hasDate {
						return true
					}
				}
			}
		}
	}
	return false
}

func isCampusGuideBody(m map[string]any) bool {
	if m["wiki"] != nil {
		return true
	}
	if m["mode"] == "live" && m["items"] != nil {
		return true
	}
	if m["mode"] == "directory" && m["items"] != nil {
		return true
	}
	return false
}

func renderBookingPreviewHuman(w io.Writer, m map[string]any) {
	preview, _ := m["booking_preview"].(map[string]any)
	payload, _ := preview["payload"].(map[string]any)
	service := strVal(m, "service")
	action := strVal(m, "action")
	token := strVal(m, "confirm_token")
	dryRun, _ := m["dry_run"].(bool)

	var pairs [][2]string
	if service != "" {
		pairs = append(pairs, [2]string{"服务", service})
	}
	if action != "" {
		actLabel := action
		if action == "book" {
			actLabel = "预约 (book)"
		} else if action == "cancel" {
			actLabel = "取消 (cancel)"
		}
		pairs = append(pairs, [2]string{"操作", actLabel})
	}
	if dryRun {
		pairs = append(pairs, [2]string{"模式", "预演（未实际提交）"})
	} else {
		pairs = append(pairs, [2]string{"模式", "正式提交"})
	}
	if payload != nil {
		for _, field := range [][2]string{
			{"campus", "校区"}, {"area", "区域"}, {"building", "楼栋"}, {"room", "房间"},
			{"resource", "场馆"}, {"id", "编号/ID"}, {"date", "日期"}, {"start", "开始时间"},
			{"end", "结束时间"}, {"title", "主题"}, {"reason", "事由"},
		} {
			if v := strVal(payload, field[0]); v != "" {
				pairs = append(pairs, [2]string{field[1], v})
			}
		}
	}
	if rem := strVal(m, "live_remaining_desc", "live_remaining"); rem != "" {
		pairs = append(pairs, [2]string{"实时余量", rem})
	}
	if apptID := strVal(m, "appointment_id"); apptID != "" {
		pairs = append(pairs, [2]string{"预约编号", apptID})
	}
	if audit := strVal(m, "audit_status"); audit != "" {
		pairs = append(pairs, [2]string{"审核状态", audit})
	}
	if reason := strVal(m, "reason"); reason != "" {
		pairs = append(pairs, [2]string{"原因", reason})
	}
	if token != "" {
		pairs = append(pairs, [2]string{"确认令牌", token})
	}
	renderKV(w, pairs)

	if conflicts, ok := m["timetable_conflicts"].([]any); ok && len(conflicts) > 0 {
		fmt.Fprintln(w, "\n课表冲突提醒:")
		var rows [][]string
		for _, item := range conflicts {
			if c, ok := item.(map[string]any); ok {
				rows = append(rows, []string{strVal(c, "course_name"), strVal(c, "start") + "-" + strVal(c, "end"), strVal(c, "location")})
			}
		}
		renderAlignedTable(w, []string{"冲突课程", "上课时间", "地点"}, rows)
	}
	if slots, ok := m["nearest_free_slots"].([]any); ok && len(slots) > 0 {
		fmt.Fprintln(w, "\n可选空闲时段:")
		var rows [][]string
		for _, item := range slots {
			if s, ok := item.(map[string]any); ok {
				rows = append(rows, []string{strVal(s, "start"), strVal(s, "end"), strVal(s, "can_appointment_number_desc")})
			}
		}
		renderAlignedTable(w, []string{"开始", "结束", "余量"}, rows)
	}
	if notes, ok := m["notes"].([]any); ok && len(notes) > 0 {
		fmt.Fprintln(w)
		for _, n := range notes {
			if s := strings.TrimSpace(fmt.Sprint(n)); s != "" && s != "<nil>" {
				fmt.Fprintf(w, "备注: %s\n", s)
			}
		}
	}
	if dryRun && m["state"] == "dry_run_ready" && token != "" && payload != nil {
		if cmdLine := buildConfirmCommand(service, action, payload, token); cmdLine != "" {
			fmt.Fprintf(w, "\n确认命令:\n  %s\n", cmdLine)
		}
	}
}

func quoteArg(s string) string {
	if strings.ContainsAny(s, " \t\"'") {
		return strconv.Quote(s)
	}
	return s
}

func buildConfirmCommand(service, action string, payload map[string]any, token string) string {
	var base string
	switch service {
	case bookingServiceSports:
		base = "seu-cli sports " + action
	case bookingServiceLibrary:
		base = "seu-cli library " + action
	case bookingServiceClassrooms:
		base = "seu-cli classrooms " + action
	case bookingServiceActivities:
		base = "seu-cli activities " + action
	default:
		return ""
	}
	parts := []string{base}
	for _, flag := range []string{"campus", "area", "building", "room", "resource", "id", "date", "start", "end", "title", "reason"} {
		if v := strVal(payload, flag); v != "" {
			parts = append(parts, "--"+flag, quoteArg(v))
		}
	}
	parts = append(parts, "--confirm", "--confirm-token", token)
	return strings.Join(parts, " ")
}

func renderDoctorHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	active := ""
	if bb, ok := m["browser_backend"].(map[string]any); ok {
		active = strVal(bb, "active")
		activeLabel := active
		if active == "chrome" {
			activeLabel = "chrome（已就绪，默认使用本机 Chrome/Edge）"
		} else if active == "ego" {
			activeLabel = "ego-browser"
		} else if active == "none" {
			activeLabel = "none（未找到可用浏览器）"
		}
		pairs = append(pairs, [2]string{"浏览器后端", activeLabel})
		if ch, ok := bb["chrome"].(map[string]any); ok {
			if ch["found"] == true || strVal(ch, "state") == "discoverable" {
				detail := strVal(ch, "browser")
				if detail == "" {
					detail = strVal(ch, "path")
				}
				if detail != "" {
					pairs = append(pairs, [2]string{"Chrome/Edge", "可用 (" + detail + ")"})
				} else {
					pairs = append(pairs, [2]string{"Chrome/Edge", "可用"})
				}
			} else {
				pairs = append(pairs, [2]string{"Chrome/Edge", "未检测到"})
			}
		}
		if nd, ok := bb["node"].(map[string]any); ok {
			if nd["found"] == true || strVal(nd, "state") == "discoverable" {
				if p := strVal(nd, "path"); p != "" {
					pairs = append(pairs, [2]string{"Node.js", "可用 (" + p + ")"})
				} else {
					pairs = append(pairs, [2]string{"Node.js", "可用"})
				}
			} else {
				pairs = append(pairs, [2]string{"Node.js", "未检测到"})
			}
		}
	}
	if ego, ok := m["ego_browser"].(map[string]any); ok {
		st := strVal(ego, "state")
		if st == "not_found" && active == "chrome" {
			pairs = append(pairs, [2]string{"ego-browser", "未安装（可选后端，已自动使用 Chrome，可忽略）"})
		} else {
			pairs = append(pairs, [2]string{"ego-browser", st})
		}
	}
	if sess, ok := m["campus_session"].(map[string]any); ok {
		st := strVal(sess, "state")
		detail := st
		if where, ok := sess["where"].(map[string]any); ok {
			if host := strVal(where, "host"); host != "" {
				detail += " (" + host + ")"
			}
		}
		if reason := strVal(sess, "reason"); reason != "" {
			detail += " - " + reason
		}
		pairs = append(pairs, [2]string{"校园会话", detail})
	}
	if sc, ok := m["seu_campus"].(map[string]any); ok {
		st := strVal(sc, "state")
		switch st {
		case "client_not_running":
			st = "client_not_running（桌面客户端未运行；仅查桌面消息/日程时需要）"
		case "client_not_installed":
			st = "client_not_installed（未安装数智东南客户端，不影响网页类命令）"
		case "unsupported_platform":
			st = "unsupported_platform（macOS 工作台助手仅限 macOS）"
		}
		pairs = append(pairs, [2]string{"数智东南桌面端", st})
	}
	if cd, ok := m["campus_desktop"].(map[string]any); ok {
		pairs = append(pairs, [2]string{"Windows 桌面端", fmt.Sprintf("%s (%s)", strVal(cd, "state"), strVal(cd, "backend"))})
	}
	renderKV(w, pairs)
}

func renderSchemaHuman(w io.Writer, m map[string]any) {
	if cmds, ok := m["commands"].([]any); ok {
		var rows [][]string
		for _, item := range cmds {
			c, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{
				joinStringSlice(c["command"], " "),
				strVal(c, "authentication"),
				strVal(c, "effect"),
				strVal(c, "description"),
			})
		}
		renderAlignedTable(w, []string{"命令", "登录要求", "操作影响", "说明"}, rows)
		return
	}
	var pairs [][2]string
	if cmdPath := joinStringSlice(m["command"], " "); cmdPath != "-" {
		pairs = append(pairs, [2]string{"命令", cmdPath})
	}
	if usage := strVal(m, "usage"); usage != "" {
		pairs = append(pairs, [2]string{"用法", usage})
	}
	if desc := strVal(m, "description"); desc != "" {
		pairs = append(pairs, [2]string{"说明", desc})
	}
	if auth := strVal(m, "authentication"); auth != "" {
		pairs = append(pairs, [2]string{"登录要求", auth})
	}
	if eff := strVal(m, "effect"); eff != "" {
		pairs = append(pairs, [2]string{"操作影响", eff})
	}
	renderKV(w, pairs)
	if params, ok := m["parameters"].([]any); ok && len(params) > 0 {
		var rows [][]string
		for _, item := range params {
			p, ok := item.(map[string]any)
			if !ok {
				continue
			}
			flags := joinStringSlice(p["flags"], ", ")
			if flags == "-" {
				flags = "(位置参数)"
			}
			req := "否"
			if p["required"] == true {
				req = "是"
			}
			def := "-"
			if dv, exists := p["default"]; exists && dv != nil {
				switch tv := dv.(type) {
				case []any:
					if len(tv) > 0 {
						def = joinStringSlice(tv, ",")
					}
				default:
					if s := strings.TrimSpace(fmt.Sprint(tv)); s != "" {
						def = s
					}
				}
			}
			rows = append(rows, []string{
				strVal(p, "name"),
				flags,
				strVal(p, "type"),
				req,
				def,
				strVal(p, "description"),
			})
		}
		renderAlignedTable(w, []string{"参数名", "Flag", "类型", "必填", "默认值", "说明"}, rows)
	}
}

func renderUndergradGradesHuman(w io.Writer, m map[string]any) {
	term := strVal(m, "term")
	if term == "" {
		term = "全部学期"
	}
	renderKV(w, [][2]string{{"学段", "本科"}, {"学期", term}})
	arr, _ := m["courses"].([]any)
	if len(arr) == 0 {
		fmt.Fprintln(w, "\n当前条件下暂无成绩记录。")
	} else {
		var rows [][]string
		for _, item := range arr {
			c, ok := item.(map[string]any)
			if !ok {
				continue
			}
			nature := strVal(c, "course_nature")
			if mode := strVal(c, "study_mode"); mode != "" && mode != "初修" {
				if nature != "" {
					nature += "/" + mode
				} else {
					nature = mode
				}
			}
			rows = append(rows, []string{
				strVal(c, "term"),
				strVal(c, "course_name"),
				strVal(c, "credits"),
				strVal(c, "score"),
				strVal(c, "grade_level"),
				nature,
			})
		}
		renderAlignedTable(w, []string{"学期", "课程", "学分", "成绩", "等级", "性质"}, rows)
	}
	if sum, ok := m["credit_summary"].(map[string]any); ok {
		fmt.Fprintln(w)
		var sp [][2]string
		sp = append(sp, [2]string{"课程统计", fmt.Sprintf("共 %s 门（通过 %s 门）", strVal(sum, "course_count"), strVal(sum, "passed_count"))})
		sp = append(sp, [2]string{"学分统计", fmt.Sprintf("已获 %s / 总修 %s 学分", strVal(sum, "earned_credits"), strVal(sum, "total_credits"))})
		if failed := strVal(sum, "failed_count"); failed != "" && failed != "0" {
			sp = append(sp, [2]string{"未通过", failed + " 门"})
		}
		if avg := strVal(sum, "weighted_avg_score"); avg != "" {
			sp = append(sp, [2]string{"加权均分", avg + "（按数值课程学分加权统计，最终绩点以教务处官方成绩单为准）"})
		}
		renderKV(w, sp)
		if byTerm, ok := sum["by_term"].([]any); ok && len(byTerm) > 0 {
			var trows [][]string
			for _, item := range byTerm {
				tm, ok := item.(map[string]any)
				if !ok {
					continue
				}
				trows = append(trows, []string{
					strVal(tm, "term"),
					strVal(tm, "course_count"),
					strVal(tm, "earned_credits"),
					strVal(tm, "weighted_avg_score"),
				})
			}
			renderAlignedTable(w, []string{"学期汇总", "门数", "已获学分", "加权均分"}, trows)
		}
	}
}

func renderGradGradesHuman(w io.Writer, m map[string]any) {
	if sum, ok := m["summary"].(map[string]any); ok && len(sum) > 0 {
		keys := make([]string, 0, len(sum))
		for k := range sum {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var pairs [][2]string
		for _, k := range keys {
			pairs = append(pairs, [2]string{k, strVal(sum, k)})
		}
		renderKV(w, pairs)
	}
	labels := [][2]string{
		{"degree_courses", "学位课程"},
		{"non_degree_courses", "非学位课程"},
		{"compulsory", "必修环节"},
		{"undergraduate", "本科补修课程"},
	}
	for _, g := range labels {
		node, ok := m[g[0]].(map[string]any)
		if !ok {
			continue
		}
		rawCols, _ := node["columns"].([]any)
		rawRows, _ := node["rows"].([]any)
		if len(rawRows) == 0 {
			continue
		}
		headers := make([]string, 0, len(rawCols))
		for _, c := range rawCols {
			headers = append(headers, fmt.Sprint(c))
		}
		rows := make([][]string, 0, len(rawRows))
		for _, r := range rawRows {
			if cells, ok := r.([]any); ok {
				row := make([]string, 0, len(cells))
				for _, cell := range cells {
					row = append(row, fmt.Sprint(cell))
				}
				rows = append(rows, row)
			}
		}
		fmt.Fprintf(w, "\n【%s】", g[1])
		renderAlignedTable(w, headers, rows)
	}
}

func renderTimetableHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	if term := strVal(m, "term"); term != "" {
		pairs = append(pairs, [2]string{"学期", term})
	}
	if qw := strVal(m, "query_week"); qw != "" && qw != "0" {
		pairs = append(pairs, [2]string{"查询周次", "第 " + qw + " 周"})
	} else if cw := strVal(m, "current_week"); cw != "" && cw != "0" {
		pairs = append(pairs, [2]string{"当前周次", "第 " + cw + " 周"})
	}
	if day := strVal(m, "day_filter"); day != "" {
		pairs = append(pairs, [2]string{"筛选星期", day})
	}
	arr, _ := m["courses"].([]any)
	pairs = append(pairs, [2]string{"课程数", strconv.Itoa(len(arr))})
	renderKV(w, pairs)
	if len(arr) == 0 {
		fmt.Fprintln(w, "\n当前查询条件下暂无课程安排。")
		return
	}
	first, _ := arr[0].(map[string]any)
	if _, isGrad := first["schedule"]; isGrad && first["start_section"] == nil {
		var rows [][]string
		for _, item := range arr {
			c, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{
				strVal(c, "year_term"),
				strVal(c, "course_name"),
				strVal(c, "teacher"),
				strVal(c, "campus"),
				strVal(c, "schedule"),
			})
		}
		renderAlignedTable(w, []string{"学年学期", "课程", "教师", "校区", "上课时间地点"}, rows)
		return
	}
	var rows [][]string
	for _, item := range arr {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		sec := "-"
		s1, s2 := strVal(c, "start_section"), strVal(c, "end_section")
		if s1 != "" && s2 != "" {
			sec = fmt.Sprintf("第%s-%s节", s1, s2)
		} else if s1 != "" {
			sec = "第" + s1 + "节"
		}
		rows = append(rows, []string{
			weekdayLabel(c["weekday"]),
			sec,
			strVal(c, "course_name"),
			strVal(c, "teacher"),
			strVal(c, "location"),
			strVal(c, "weeks_text"),
		})
	}
	renderAlignedTable(w, []string{"星期", "节次", "课程", "教师", "地点", "周次"}, rows)
}

func renderExamsHuman(w io.Writer, m map[string]any) {
	termStr := ""
	switch tv := m["term"].(type) {
	case string:
		termStr = strings.TrimSpace(tv)
	case map[string]any:
		y, s := strVal(tv, "year"), strVal(tv, "season")
		termStr = strings.TrimSpace(y + " " + s)
	}
	arr, _ := m["exams"].([]any)
	if len(arr) == 0 {
		if termStr != "" {
			fmt.Fprintf(w, "\n当前学期（%s）暂无考试安排。\n", termStr)
		} else {
			fmt.Fprintln(w, "\n当前学期暂无考试安排。")
		}
		return
	}
	if termStr != "" {
		renderKV(w, [][2]string{{"学期", termStr}, {"考试场次", strconv.Itoa(len(arr))}})
	}
	var rows [][]string
	for _, item := range arr {
		e, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rows = append(rows, []string{
			strVal(e, "course_name"),
			strVal(e, "date"),
			strVal(e, "time"),
			strVal(e, "location"),
			strVal(e, "seat"),
		})
	}
	renderAlignedTable(w, []string{"课程", "日期", "时间", "地点", "座位"}, rows)
}

func renderSportsResourcesHuman(w io.Writer, m map[string]any) {
	arr, _ := m["resources"].([]any)
	var pairs [][2]string
	pairs = append(pairs, [2]string{"场馆数", strconv.Itoa(len(arr))})
	if c := strVal(m, "campus_filter"); c != "" {
		pairs = append(pairs, [2]string{"校区筛选", c})
	}
	if k := strVal(m, "keyword_filter"); k != "" {
		pairs = append(pairs, [2]string{"关键词", k})
	}
	renderKV(w, pairs)
	if len(arr) == 0 {
		fmt.Fprintln(w, "\n暂无匹配的体育场馆。")
		return
	}
	var rows [][]string
	for _, item := range arr {
		r, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rows = append(rows, []string{
			strVal(r, "name"),
			strVal(r, "type"),
			strVal(r, "campus"),
			strVal(r, "capacity"),
			strVal(r, "department"),
			strVal(r, "available_number"),
		})
	}
	renderAlignedTable(w, []string{"场馆", "类型", "校区", "容量", "所属部门", "可约数"}, rows)
}

func renderSportsSlotsHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	if res := strVal(m, "resource"); res != "" {
		pairs = append(pairs, [2]string{"场馆", res})
	}
	if d := strVal(m, "date"); d != "" {
		pairs = append(pairs, [2]string{"日期", d})
	}
	if rt := strVal(m, "resource_type"); rt != "" {
		pairs = append(pairs, [2]string{"类型", rt})
	}
	renderKV(w, pairs)
	arr, _ := m["slots"].([]any)
	if len(arr) == 0 {
		fmt.Fprintln(w, "\n该日期暂无可预约时段。")
		return
	}
	var rows [][]string
	for _, item := range arr {
		s, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rem := strVal(s, "can_appointment_number_desc")
		if rem == "" {
			rem = strVal(s, "can_appointment_number")
		}
		rows = append(rows, []string{strVal(s, "start"), strVal(s, "end"), rem})
	}
	renderAlignedTable(w, []string{"开始", "结束", "余量"}, rows)
}

func renderSportsAppointmentsHuman(w io.Writer, m map[string]any) {
	arr, _ := m["appointments"].([]any)
	if len(arr) == 0 {
		fmt.Fprintln(w, "\n暂无体育场馆预约记录。")
		return
	}
	var rows [][]string
	for _, item := range arr {
		a, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rows = append(rows, []string{
			strVal(a, "id"),
			strVal(a, "resource"),
			strVal(a, "appointment_date_text"),
			strVal(a, "start"),
			strVal(a, "end"),
			formatSportsAppointmentState(a),
		})
	}
	renderAlignedTable(w, []string{"预约ID", "场馆", "日期", "开始", "结束", "状态"}, rows)
	total := 0
	if tv, ok := m["total_count"].(float64); ok {
		total = int(tv)
	}
	offset := 0
	if ov, ok := m["offset"].(float64); ok {
		offset = int(ov)
	}
	if total > 0 {
		fmt.Fprintf(w, "\n共 %d 条记录（当前显示 %d-%d）\n", total, offset+1, offset+len(arr))
	}
}

func renderNoticesSourcesHuman(w io.Writer, m map[string]any) {
	arr, _ := m["sources"].([]any)
	renderKV(w, [][2]string{{"通知源数", strconv.Itoa(len(arr))}})
	if len(arr) == 0 {
		fmt.Fprintln(w, "\n没有匹配的公开通知源。")
		return
	}
	var rows [][]string
	for _, item := range arr {
		s, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rows = append(rows, []string{
			strVal(s, "name", "id"),
			strVal(s, "category"),
			strVal(s, "url"),
		})
	}
	renderAlignedTable(w, []string{"名称", "分类", "链接"}, rows)
}

func renderNoticesItemsHuman(w io.Writer, m map[string]any) {
	arr, _ := m["items"].([]any)
	if note := strVal(m, "note"); note != "" {
		renderKV(w, [][2]string{{"提示", note}})
	}
	if len(arr) == 0 {
		if strVal(m, "note") == "" {
			fmt.Fprintln(w, "\n暂无匹配的通知条目。")
		}
		return
	}
	renderKV(w, [][2]string{{"条数", strconv.Itoa(len(arr))}})
	var rows [][]string
	for _, item := range arr {
		n, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rows = append(rows, []string{
			strVal(n, "date", "published_at"),
			strVal(n, "category"),
			strVal(n, "source_name", "source"),
			strVal(n, "title"),
			strVal(n, "url"),
		})
	}
	renderAlignedTable(w, []string{"日期", "分类", "来源", "标题", "链接"}, rows)
}

func renderNoticesDigestHuman(w io.Writer, m map[string]any) {
	if total := strVal(m, "total"); total != "" {
		renderKV(w, [][2]string{{"汇总条数", total}})
	}
	groups, _ := m["groups"].([]any)
	if len(groups) == 0 {
		fmt.Fprintln(w, "\n暂无匹配的通知汇总。")
		return
	}
	for _, gRaw := range groups {
		g, ok := gRaw.(map[string]any)
		if !ok {
			continue
		}
		cat := strVal(g, "category", "name")
		cnt := strVal(g, "count")
		fmt.Fprintf(w, "\n【%s】(%s 条)", cat, cnt)
		var rows [][]string
		if srcs, ok := g["sources"].([]any); ok {
			for _, sRaw := range srcs {
				s, ok := sRaw.(map[string]any)
				if !ok {
					continue
				}
				srcName := strVal(s, "source_name", "source")
				if items, ok := s["items"].([]any); ok {
					for _, itRaw := range items {
						it, ok := itRaw.(map[string]any)
						if !ok {
							continue
						}
						rows = append(rows, []string{
							strVal(it, "date"),
							srcName,
							strVal(it, "title"),
							strVal(it, "url"),
						})
					}
				}
			}
		} else if items, ok := g["items"].([]any); ok {
			for _, itRaw := range items {
				it, ok := itRaw.(map[string]any)
				if !ok {
					continue
				}
				rows = append(rows, []string{
					strVal(it, "date"),
					strVal(it, "source_name", "source"),
					strVal(it, "title"),
					strVal(it, "url"),
				})
			}
		}
		if len(rows) > 0 {
			renderAlignedTable(w, []string{"日期", "来源", "标题", "链接"}, rows)
		} else {
			fmt.Fprintln(w)
		}
	}
}

func renderCampusGuideHuman(w io.Writer, m map[string]any) {
	if m["mode"] == "live" {
		renderWikiItems(w, m)
		return
	}
	arr, _ := m["items"].([]any)
	if len(arr) > 0 {
		var rows [][]string
		for _, item := range arr {
			r, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{
				strVal(r, "name"),
				strVal(r, "phone"),
				strVal(r, "note"),
			})
		}
		renderAlignedTable(w, []string{"条目", "电话", "说明"}, rows)
	} else {
		fmt.Fprintln(w, "\n离线指南中未找到匹配条目。")
	}
	if wiki, ok := m["wiki"].(map[string]any); ok {
		fmt.Fprintln(w, "\n【SEU Wiki 检索结果】")
		renderWikiItems(w, wiki)
	}
}

func renderWikiItems(w io.Writer, m map[string]any) {
	arr, _ := m["items"].([]any)
	if len(arr) == 0 {
		fmt.Fprintln(w, "\nSEU Wiki 暂无匹配条目。")
		return
	}
	var rows [][]string
	for i, item := range arr {
		r, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tag := strVal(r, "category", "section", "tag", "rank")
		if tag == "" {
			tag = strconv.Itoa(i + 1)
		}
		title := strVal(r, "title", "name", "topic")
		link := strVal(r, "url", "link", "href")
		if link == "" {
			link = strVal(r, "summary", "description")
		}
		rows = append(rows, []string{tag, title, link})
	}
	renderAlignedTable(w, []string{"排名/分类", "标题", "链接/摘要"}, rows)
}

func renderCampusCalendarHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	if y := strVal(m, "year"); y != "" {
		pairs = append(pairs, [2]string{"学年", y})
	}
	if title := strVal(m, "title"); title != "" {
		pairs = append(pairs, [2]string{"标题", title})
	}
	if src := strVal(m, "source"); src != "" {
		pairs = append(pairs, [2]string{"来源", src})
	}
	if mode := strVal(m, "mode"); mode != "" {
		pairs = append(pairs, [2]string{"读取方式", mode})
	}
	renderKV(w, pairs)
	if arr, ok := m["attachments"].([]any); ok && len(arr) > 0 {
		var rows [][]string
		for i, item := range arr {
			a, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{strconv.Itoa(i + 1), strVal(a, "name", "title"), strVal(a, "url")})
		}
		renderAlignedTable(w, []string{"序号", "附件名称", "链接"}, rows)
	}
}

func renderCampusDormHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	for _, f := range [][2]string{
		{"entry", "官方入口"}, {"note", "说明"}, {"electricity", "电费查询"},
		{"housing", "住宿管理"}, {"return", "归寝登记"}, {"source", "官方来源"},
	} {
		if v := strVal(m, f[0]); v != "" {
			pairs = append(pairs, [2]string{f[1], v})
		}
	}
	renderKV(w, pairs)
	if help, ok := m["help"].([]any); ok && len(help) > 0 {
		var rows [][]string
		for _, item := range help {
			h, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{strVal(h, "campus"), strVal(h, "phone")})
		}
		renderAlignedTable(w, []string{"校区", "宿管联系电话"}, rows)
	}
}

func renderCampusShuttleHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	if le, ok := m["live_entry"].(map[string]any); ok {
		if name := strVal(le, "name"); name != "" {
			pairs = append(pairs, [2]string{"实时入口", name})
		}
		if note := strVal(le, "note"); note != "" {
			pairs = append(pairs, [2]string{"说明", note})
		}
	}
	renderKV(w, pairs)
	if srcs, ok := m["public_sources"].([]any); ok && len(srcs) > 0 {
		var rows [][]string
		for _, item := range srcs {
			s, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{strVal(s, "name"), strVal(s, "url")})
		}
		renderAlignedTable(w, []string{"公开公告来源", "链接"}, rows)
	}
}

func renderCampusDesktopHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	if ym := strVal(m, "year_month"); ym != "" {
		pairs = append(pairs, [2]string{"月份", ym})
	}
	if reason := strVal(m, "reason"); reason != "" {
		pairs = append(pairs, [2]string{"原因", reason})
	}
	if errMsg := strVal(m, "error"); errMsg != "" {
		pairs = append(pairs, [2]string{"错误", errMsg})
	}
	renderKV(w, pairs)
	if convs, ok := m["conversations"].([]any); ok && len(convs) > 0 {
		var rows [][]string
		for _, item := range convs {
			c, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{strVal(c, "title", "name"), strVal(c, "time"), strVal(c, "preview", "summary")})
		}
		renderAlignedTable(w, []string{"会话", "时间", "摘要"}, rows)
	}
	if notifs, ok := m["notifications"].([]any); ok && len(notifs) > 0 {
		var rows [][]string
		for _, item := range notifs {
			n, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{strVal(n, "title"), strVal(n, "time"), strVal(n, "summary", "body")})
		}
		renderAlignedTable(w, []string{"通知", "时间", "内容"}, rows)
	}
	if events, ok := m["events"].([]any); ok && len(events) > 0 {
		var rows [][]string
		for _, item := range events {
			e, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{strVal(e, "date"), strVal(e, "time"), strVal(e, "title", "name"), strVal(e, "location")})
		}
		renderAlignedTable(w, []string{"日期", "时间", "日程", "地点"}, rows)
	}
}

func renderServicesOrCatalogHuman(w io.Writer, m map[string]any) {
	if note := strVal(m, "note"); note != "" {
		renderKV(w, [][2]string{{"备注", note}})
	}
	if single, ok := m["service"].(map[string]any); ok {
		var pairs [][2]string
		pairs = append(pairs, [2]string{"服务", strVal(single, "name")})
		if st := strVal(single, "state"); st != "" {
			pairs = append(pairs, [2]string{"状态", st})
		}
		if portal := strVal(single, "portal"); portal != "" {
			pairs = append(pairs, [2]string{"入口", portal})
		}
		if cmds := joinStringSlice(single["commands"], ", "); cmds != "-" {
			pairs = append(pairs, [2]string{"命令", cmds})
		}
		if note := strVal(single, "note"); note != "" {
			pairs = append(pairs, [2]string{"说明", note})
		}
		renderKV(w, pairs)
		return
	}
	arr, _ := m["services"].([]any)
	if len(arr) == 0 {
		fmt.Fprintln(w, "\n未找到匹配的服务。")
		return
	}
	if m["scope"] == "service_survey" {
		var rows [][]string
		for _, item := range arr {
			s, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{
				strVal(s, "area"),
				strVal(s, "name"),
				strVal(s, "evidence"),
				joinStringSlice(s["commands"], ", "),
				strVal(s, "read"),
			})
		}
		renderAlignedTable(w, []string{"领域", "服务", "核验", "命令", "说明"}, rows)
		return
	}
	var rows [][]string
	for _, item := range arr {
		s, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rows = append(rows, []string{
			strVal(s, "name"),
			strVal(s, "state"),
			joinStringSlice(s["commands"], ", "),
			strVal(s, "note", "subtitle"),
		})
	}
	renderAlignedTable(w, []string{"服务", "状态", "命令", "说明"}, rows)
}

func renderPortalAppsHuman(w io.Writer, m map[string]any) {
	arr, _ := m["services"].([]any)
	renderKV(w, [][2]string{{"应用数量", strconv.Itoa(len(arr))}})
	var rows [][]string
	for i, item := range arr {
		rows = append(rows, []string{strconv.Itoa(i + 1), fmt.Sprint(item)})
	}
	renderAlignedTable(w, []string{"序号", "应用名称"}, rows)
}

func renderBalanceHuman(w io.Writer, m map[string]any) {
	accounts, ok := m["accounts"].(map[string]any)
	if !ok || len(accounts) == 0 {
		renderFallbackHuman(w, m)
		return
	}
	order := []string{"card", "network"}
	seen := map[string]bool{}
	keys := make([]string, 0, len(accounts))
	for _, k := range order {
		if _, ok := accounts[k]; ok {
			keys = append(keys, k)
			seen[k] = true
		}
	}
	for k := range accounts {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	labels := map[string]string{"card": "校园卡", "network": "校园网"}
	var rows [][]string
	for _, k := range keys {
		acc, ok := accounts[k].(map[string]any)
		if !ok {
			continue
		}
		name := labels[k]
		if name == "" {
			name = k
		}
		bal := "-"
		if amt := strVal(acc, "amount"); amt != "" {
			bal = amt
			if unit := strVal(acc, "unit"); unit != "" {
				bal += " " + unit
			}
		}
		info := strVal(acc, "source", "hint", "reason")
		rows = append(rows, []string{name, strVal(acc, "state"), bal, info})
	}
	renderAlignedTable(w, []string{"账户", "状态", "余额", "来源/说明"}, rows)
}

func renderNetworkHuman(w io.Writer, m map[string]any) {
	if m["used_traffic"] != nil || m["billing_method"] != nil {
		var pairs [][2]string
		if v := m["used_traffic"]; v != nil {
			pairs = append(pairs, [2]string{"已用流量", formatValueUnit(v)})
		}
		if v := m["balance"]; v != nil {
			pairs = append(pairs, [2]string{"账户余额", formatValueUnit(v)})
		}
		if v := strVal(m, "billing_method"); v != "" {
			pairs = append(pairs, [2]string{"计费方式", v})
		}
		if v := strVal(m, "account_status", "status"); v != "" {
			pairs = append(pairs, [2]string{"账户状态", v})
		}
		renderKV(w, pairs)
		return
	}
	var pairs [][2]string
	if y := strVal(m, "year"); y != "" {
		pairs = append(pairs, [2]string{"年份", y})
	}
	if r := strVal(m, "range"); r != "" {
		pairs = append(pairs, [2]string{"范围", r})
	}
	if p := strVal(m, "page"); p != "" {
		pairs = append(pairs, [2]string{"页码", p})
	}
	renderKV(w, pairs)
	arr, _ := m["records"].([]any)
	if len(arr) == 0 {
		fmt.Fprintln(w, "\n当前页暂无记录。")
		return
	}
	renderDynamicMapTable(w, arr)
}

func renderDynamicMapTable(w io.Writer, arr []any) {
	if len(arr) == 0 {
		return
	}
	first, ok := arr[0].(map[string]any)
	if !ok {
		return
	}
	keys := make([]string, 0, len(first))
	for k := range first {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var rows [][]string
	for _, item := range arr {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		vals := make([]string, len(keys))
		for i, k := range keys {
			vals[i] = formatValueUnit(row[k])
		}
		rows = append(rows, vals)
	}
	renderAlignedTable(w, keys, rows)
}

func renderRechargeGuideHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	if entry := strVal(m, "recharge_entry"); entry != "" {
		pairs = append(pairs, [2]string{"充值入口", entry})
	}
	if amt := strVal(m, "amount_yuan"); amt != "" {
		pairs = append(pairs, [2]string{"计划金额", amt + " 元"})
	}
	renderKV(w, pairs)
	if steps, ok := m["steps"].([]any); ok && len(steps) > 0 {
		fmt.Fprintln(w, "\n操作步骤:")
		for i, step := range steps {
			fmt.Fprintf(w, "  %d. %s\n", i+1, fmt.Sprint(step))
		}
	}
	if card := strVal(m, "ascii_card"); card != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, card)
	}
}

func renderRechargeStatusHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	if m["card_balance"] != nil {
		pairs = append(pairs, [2]string{"校园卡余额", formatValueUnit(m["card_balance"])})
	}
	if m["per_transaction_limit"] != nil {
		pairs = append(pairs, [2]string{"单笔限额", formatValueUnit(m["per_transaction_limit"])})
	}
	if v := strVal(m, "bank_card_bound"); v != "" {
		pairs = append(pairs, [2]string{"银行卡绑定", v})
	}
	if host := strVal(m, "payment_host"); host != "" {
		pairs = append(pairs, [2]string{"支付站点", host})
	}
	renderKV(w, pairs)
	if methods, ok := m["methods"].([]any); ok && len(methods) > 0 {
		var rows [][]string
		for _, item := range methods {
			mt, ok := item.(map[string]any)
			if !ok {
				continue
			}
			sel := "-"
			if mt["selected"] == true {
				sel = "默认选中"
			}
			rows = append(rows, []string{
				strVal(mt, "key", "id"),
				strVal(mt, "label", "name"),
				sel,
			})
		}
		renderAlignedTable(w, []string{"方式代码", "支付方式", "默认"}, rows)
	}
}

func renderRechargeAlertHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	bal := strVal(m, "balance")
	if unit := strVal(m, "unit"); unit != "" && bal != "" {
		bal += " " + unit
	}
	if bal != "" {
		pairs = append(pairs, [2]string{"校园卡余额", bal})
	}
	if th := strVal(m, "threshold"); th != "" {
		pairs = append(pairs, [2]string{"提醒阈值", th + " 元"})
	}
	if below := strVal(m, "below_threshold"); below != "" {
		pairs = append(pairs, [2]string{"低于阈值", below})
	}
	if src := strVal(m, "source"); src != "" {
		pairs = append(pairs, [2]string{"数据来源", src})
	}
	if cmd := strVal(m, "recharge_command"); cmd != "" {
		pairs = append(pairs, [2]string{"充值命令", cmd})
	}
	if entry := strVal(m, "recharge_entry"); entry != "" {
		pairs = append(pairs, [2]string{"充值入口", entry})
	}
	if note := strVal(m, "payment_note"); note != "" {
		pairs = append(pairs, [2]string{"支付说明", note})
	}
	renderKV(w, pairs)
}

func renderFinanceHuman(w io.Writer, m map[string]any) {
	if table, ok := m["table"].(map[string]any); ok {
		renderFinanceReimburseTable(w, m, table)
		return
	}
	if tickets, ok := m["tickets"].(map[string]any); ok {
		arr, _ := tickets["rows"].([]any)
		if len(arr) == 0 {
			fmt.Fprintln(w, "\n暂无电子票据记录。")
			return
		}
		var rows [][]string
		for _, item := range arr {
			r, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{
				strVal(r, "itemName", "feeName", "projectName", "name", "billName"),
				strVal(r, "amount", "money", "payMoney", "totalAmount"),
				strVal(r, "status", "invoiceStatus", "stateName"),
				strVal(r, "invoiceDate", "payTime", "createTime", "date"),
				strVal(r, "pdfUrl", "url", "invoiceUrl"),
			})
		}
		renderAlignedTable(w, []string{"项目", "金额", "状态", "日期", "电子票据链接"}, rows)
		return
	}
	if due, ok := m["due"].(map[string]any); ok {
		if depts, ok := due["departments"].(map[string]any); ok {
			if arr, ok := depts["rows"].([]any); ok && len(arr) > 0 {
				fmt.Fprintln(w, "\n【欠费部门汇总】")
				renderDynamicMapTable(w, arr)
			} else {
				fmt.Fprintln(w, "\n【欠费部门汇总】无欠费记录。")
			}
		}
	}
	if paid, ok := m["paid"].(map[string]any); ok {
		if items, ok := paid["items"].(map[string]any); ok {
			if arr, ok := items["rows"].([]any); ok && len(arr) > 0 {
				fmt.Fprintln(w, "\n【已缴项目】")
				renderDynamicMapTable(w, arr)
			}
		}
		if recs, ok := paid["records"].([]any); ok {
			for _, recRaw := range recs {
				rec, ok := recRaw.(map[string]any)
				if !ok {
					continue
				}
				if arr, ok := rec["rows"].([]any); ok && len(arr) > 0 {
					fmt.Fprintln(w, "\n【已缴记录】")
					renderDynamicMapTable(w, arr)
				}
			}
		}
	}
}

func renderFinanceReimburseTable(w io.Writer, m, table map[string]any) {
	if arr, ok := table["rows"].([]any); !ok || len(arr) == 0 {
		marker := strVal(table, "empty_marker")
		if marker != "" {
			fmt.Fprintf(w, "\n暂无记录（页面标记：%s）。\n", marker)
		} else {
			fmt.Fprintln(w, "\n暂无相关记录。")
		}
		return
	}
	rawCols, _ := table["columns"].([]any)
	fields := make([]string, 0, len(rawCols))
	headers := make([]string, 0, len(rawCols))
	for _, cRaw := range rawCols {
		c, ok := cRaw.(map[string]any)
		if !ok {
			continue
		}
		f := strVal(c, "field")
		lbl := strVal(c, "label")
		if lbl == "" {
			lbl = f
		}
		fields = append(fields, f)
		headers = append(headers, lbl)
	}
	arr, _ := table["rows"].([]any)
	var rows [][]string
	for _, rRaw := range arr {
		r, ok := rRaw.(map[string]any)
		if !ok {
			continue
		}
		vals := make([]string, len(fields))
		for i, f := range fields {
			vals[i] = strVal(r, f)
		}
		rows = append(rows, vals)
	}
	renderAlignedTable(w, headers, rows)
}

func renderActivitiesHuman(w io.Writer, m map[string]any) {
	if ca, ok := m["campus_activities"].(map[string]any); ok {
		arr, _ := ca["rows"].([]any)
		fmt.Fprintf(w, "\n【校园文化活动】(%d 条)", len(arr))
		if len(arr) > 0 {
			var rows [][]string
			for _, item := range arr {
				r, ok := item.(map[string]any)
				if !ok {
					continue
				}
				rows = append(rows, []string{
					strVal(r, "mc", "hdmc", "title", "name", "xmmc"),
					strVal(r, "hdkssj", "kssj", "time", "date"),
					strVal(r, "hddd", "dd", "location"),
					strVal(r, "zt", "status", "hdzt"),
				})
			}
			renderAlignedTable(w, []string{"活动名称", "时间", "地点", "状态"}, rows)
		} else {
			fmt.Fprintln(w)
		}
	}
	if lists, ok := m["lists"].([]any); ok {
		sectionTitles := map[string]string{
			"activity_center": "第二课堂活动中心",
			"my_activities":   "我的第二课堂活动",
			"my_hours":        "我的志愿/二课学时",
		}
		for _, lRaw := range lists {
			l, ok := lRaw.(map[string]any)
			if !ok {
				continue
			}
			key := strVal(l, "key")
			title := sectionTitles[key]
			if title == "" {
				title = key
			}
			arr, _ := l["rows"].([]any)
			fmt.Fprintf(w, "\n【%s】(%d 条)", title, len(arr))
			if len(arr) == 0 {
				fmt.Fprintln(w, " 无记录")
				continue
			}
			if key == "my_hours" {
				var rows [][]string
				for _, item := range arr {
					r, ok := item.(map[string]any)
					if !ok {
						continue
					}
					rows = append(rows, []string{
						strVal(r, "nj"),
						strVal(r, "xymc"),
						strVal(r, "hds"),
						strVal(r, "fwzsc"),
						strVal(r, "cgs"),
						strVal(r, "grxjmc"),
					})
				}
				renderAlignedTable(w, []string{"年级", "学院", "活动数", "总学时", "成功数", "星级"}, rows)
			} else {
				var rows [][]string
				for _, item := range arr {
					r, ok := item.(map[string]any)
					if !ok {
						continue
					}
					rows = append(rows, []string{
						strVal(r, "id", "hdid", "xmid"),
						func() string { if v := strVal(r, "xmmc", "hdmc", "mc", "title", "name"); v != "" { return v }; if hd, ok := r["hd"].(map[string]any); ok { return strVal(hd, "mc", "hdmc", "xmmc", "title", "name") }; return "" }(),
						strVal(r, "kssj", "hdkssj", "bmsj", "time"),
						strVal(r, "fqdw", "fqzz", "department"),
						strVal(r, "zt", "status", "shzt"),
					})
				}
				renderAlignedTable(w, []string{"ID", "活动名称", "时间", "发起单位", "状态"}, rows)
			}
		}
	}
}

func renderTodayHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	date := strVal(m, "date")
	wd := strVal(m, "weekday")
	if date != "" {
		if wd != "" {
			pairs = append(pairs, [2]string{"日期", fmt.Sprintf("%s (%s)", date, wd)})
		} else {
			pairs = append(pairs, [2]string{"日期", date})
		}
	}
	if campus := strVal(m, "campus"); campus != "" {
		pairs = append(pairs, [2]string{"校区", campus})
	}
	if m["offline"] == true {
		pairs = append(pairs, [2]string{"模式", "离线汇总"})
	}
	renderKV(w, pairs)

	secs, ok := m["sections"].(map[string]any)
	if !ok {
		return
	}
	order := []string{"timetable", "notices", "messages", "session_env"}
	labels := map[string]string{
		"timetable":   "今日课表",
		"notices":     "通知讲座",
		"messages":    "桌面消息",
		"session_env": "运行环境",
	}
	seen := map[string]bool{}
	var rows [][]string
	addRow := func(k string) {
		sec, ok := secs[k].(map[string]any)
		if !ok {
			return
		}
		name := labels[k]
		if name == "" {
			name = k
		}
		rows = append(rows, []string{name, strVal(sec, "status"), strVal(sec, "summary")})
	}
	for _, k := range order {
		if _, ok := secs[k]; ok {
			addRow(k)
			seen[k] = true
		}
	}
	extra := make([]string, 0)
	for k := range secs {
		if !seen[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		addRow(k)
	}
	renderAlignedTable(w, []string{"模块", "状态", "摘要"}, rows)

	if tt, ok := secs["timetable"].(map[string]any); ok {
		if courses, ok := tt["courses"].([]any); ok && len(courses) > 0 {
			fmt.Fprintln(w, "\n【今日课程】")
			var crows [][]string
			for _, item := range courses {
				c, ok := item.(map[string]any)
				if !ok {
					continue
				}
				sec := "-"
				if s1, s2 := strVal(c, "start_section"), strVal(c, "end_section"); s1 != "" && s2 != "" {
					sec = fmt.Sprintf("第%s-%s节", s1, s2)
				}
				crows = append(crows, []string{sec, strVal(c, "course_name"), strVal(c, "location"), strVal(c, "teacher")})
			}
			renderAlignedTable(w, []string{"节次", "课程", "地点", "教师"}, crows)
		}
	}
	if nt, ok := secs["notices"].(map[string]any); ok {
		if items, ok := nt["items"].([]any); ok && len(items) > 0 {
			fmt.Fprintln(w, "\n【最新本地通知/讲座】")
			var nrows [][]string
			for _, item := range items {
				n, ok := item.(map[string]any)
				if !ok {
					continue
				}
				nrows = append(nrows, []string{strVal(n, "date"), strVal(n, "category"), strVal(n, "title")})
			}
			renderAlignedTable(w, []string{"日期", "分类", "标题"}, nrows)
		}
	}
}

func renderOfficialGuideHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	if entry := strVal(m, "entry"); entry != "" {
		pairs = append(pairs, [2]string{"官方入口", entry})
	}
	if guide := strVal(m, "guidance"); guide != "" {
		pairs = append(pairs, [2]string{"说明", guide})
	}
	renderKV(w, pairs)
	if srcs, ok := m["sources"].([]any); ok && len(srcs) > 0 {
		var rows [][]string
		for _, item := range srcs {
			s, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{strVal(s, "name"), strVal(s, "url")})
		}
		renderAlignedTable(w, []string{"公开来源", "链接"}, rows)
	}
	if mods, ok := m["modules"].([]any); ok && len(mods) > 0 {
		var rows [][]string
		for _, item := range mods {
			mod, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rows = append(rows, []string{strVal(mod, "name"), strVal(mod, "guidance")})
		}
		renderAlignedTable(w, []string{"模块", "说明"}, rows)
	}
}

func renderSessionHuman(w io.Writer, m map[string]any) {
	var pairs [][2]string
	if sp := strVal(m, "space"); sp != "" {
		pairs = append(pairs, [2]string{"任务空间", sp})
	}
	if where, ok := m["where"].(map[string]any); ok {
		if host := strVal(where, "host"); host != "" {
			pairs = append(pairs, [2]string{"当前站点", host})
		}
		if title := strVal(where, "title"); title != "" {
			pairs = append(pairs, [2]string{"页面标题", title})
		}
		if u := strVal(where, "url", "href"); u != "" {
			pairs = append(pairs, [2]string{"当前页面", u})
		}
	}
	if reason := strVal(m, "reason"); reason != "" {
		pairs = append(pairs, [2]string{"原因", reason})
	}
	renderKV(w, pairs)
}

func renderGenericItemsHuman(w io.Writer, m map[string]any) {
	arr, ok := m["items"].([]any)
	if !ok || len(arr) == 0 {
		fmt.Fprintln(w, "\n暂无条目。")
		return
	}
	if _, isStr := arr[0].(string); isStr {
		var rows [][]string
		for i, item := range arr {
			rows = append(rows, []string{strconv.Itoa(i + 1), fmt.Sprint(item)})
		}
		renderAlignedTable(w, []string{"序号", "名称"}, rows)
		return
	}
	renderDynamicMapTable(w, arr)
}

func renderFallbackHuman(w io.Writer, m map[string]any) {
	skip := map[string]bool{"state": true, "message": true, "hint": true}
	keys := make([]string, 0, len(m))
	for k := range m {
		if !skip[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var pairs [][2]string
	for _, k := range keys {
		v := m[k]
		switch tv := v.(type) {
		case string:
			pairs = append(pairs, [2]string{k, tv})
		case float64:
			pairs = append(pairs, [2]string{k, strVal(m, k)})
		case bool:
			pairs = append(pairs, [2]string{k, fmt.Sprint(tv)})
		default:
			b, _ := json.Marshal(tv)
			pairs = append(pairs, [2]string{k, truncateDisplayWidth(string(b), 120)})
		}
	}
	renderKV(w, pairs)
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

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type mcpGroupDef struct {
	Name           string
	Description    string
	Actions        map[string]string
	ActionOrder    []string
	ActionDefaults map[string]object
	ReadOnly       bool
	Destructive    bool
	OpenWorld      bool
}

var mcpDomainGroups = []mcpGroupDef{
	{
		Name:        "seu_academic",
		Description: "教务/课表/成绩/考试/跑操/奖助(支持本科与研究生)。常用: timetable(level,term,week), grades(level,term), exams(level), pe, suzhi_lectures, aid, lectures, certificate_types, degree_progress, blind_review。",
		ActionOrder: []string{"timetable", "exams", "grades", "pe", "suzhi_lectures", "aid", "lectures", "certificate_types", "degree_progress", "blind_review"},
		Actions: map[string]string{
			"timetable":         "seu_academic_timetable",
			"exams":             "seu_academic_exams",
			"grades":            "seu_grades",
			"pe":                "seu_academic_pe",
			"suzhi_lectures":    "seu_academic_suzhi_lectures",
			"aid":               "seu_academic_aid",
			"lectures":          "seu_academic_lectures",
			"certificate_types": "seu_academic_certificate_types",
			"degree_progress":   "seu_academic_degree_progress",
			"blind_review":      "seu_academic_blind_review",
		},
		ReadOnly: true, OpenWorld: true,
	},
	{
		Name:        "seu_campus",
		Description: "校园指南/宿舍/消息/日程/校历/班车/服务目录。常用: guide(keyword,section,live), messages(filter,limit), schedule, calendar(year), dorm, shuttle, services, catalog。",
		ActionOrder: []string{"guide", "dorm", "messages", "schedule", "calendar", "shuttle", "services", "catalog"},
		Actions: map[string]string{
			"guide":    "seu_campus_guide",
			"dorm":     "seu_campus_dorm",
			"messages": "seu_campus_messages",
			"schedule": "seu_campus_schedule",
			"calendar": "seu_campus_calendar",
			"shuttle":  "seu_campus_shuttle",
			"services": "seu_services",
			"catalog":  "seu_catalog",
		},
		ReadOnly: true, OpenWorld: false,
	},
	{
		Name:        "seu_card_finance",
		Description: "一卡通/消费/充值/校园网/财务。常用: balance(account), spending(from,to), recharge_status, recharge_guide(amount), network_summary, network_bills, network_topups, finance_bills, finance_invoices, finance_projects, finance_reimbursements, finance_remuneration。",
		ActionOrder: []string{"balance", "spending", "recharge_status", "recharge_open", "recharge_alert", "recharge_guide", "network_summary", "network_bills", "network_topups", "finance_bills", "finance_invoices", "finance_projects", "finance_reimbursements", "finance_remuneration"},
		Actions: map[string]string{
			"balance":                "seu_balance",
			"spending":               "seu_spending",
			"recharge_status":        "seu_recharge_status",
			"recharge_open":          "seu_recharge_open",
			"recharge_alert":         "seu_recharge_alert",
			"recharge_guide":         "seu_recharge_guide",
			"network_summary":        "seu_network_summary",
			"network_bills":          "seu_network_bills",
			"network_topups":         "seu_network_topups",
			"finance_bills":          "seu_finance_bills",
			"finance_invoices":       "seu_finance_invoices",
			"finance_projects":       "seu_finance_projects",
			"finance_reimbursements": "seu_finance_reimbursements",
			"finance_remuneration":   "seu_finance_remuneration",
		},
		ReadOnly: false, Destructive: false, OpenWorld: true,
	},
	{
		Name:        "seu_booking",
		Description: "图书馆/体育馆/空教室/二课查询与预约(默认离线预演,加confirm提交)。常用: library_rooms, library_loans, library_book, sports_resources, sports_slots(resource,date), sports_appointments, sports_book, classrooms_find, activities_list, activities_book。",
		ActionOrder: []string{"library_rooms", "library_loans", "library_book", "library_cancel", "sports_resources", "sports_slots", "sports_appointments", "sports_book", "sports_cancel", "classrooms_find", "classrooms_book", "classrooms_tree", "activities_list", "activities_book"},
		Actions: map[string]string{
			"library_rooms":       "seu_library_rooms",
			"library_loans":       "seu_library_loans",
			"library_book":        "seu_library_book",
			"library_cancel":      "seu_library_cancel",
			"sports_resources":    "seu_sports",
			"sports_slots":        "seu_sports",
			"sports_appointments": "seu_sports",
			"sports_book":         "seu_sports_book",
			"sports_cancel":       "seu_sports_cancel",
			"classrooms_find":     "seu_classrooms_find",
			"classrooms_book":     "seu_classrooms_book",
			"classrooms_tree":     "seu_classrooms",
			"activities_list":     "seu_activities",
			"activities_book":     "seu_activities_book",
		},
		ActionDefaults: map[string]object{
			"sports_resources": {"resources": true},
		},
		ReadOnly: false, Destructive: true, OpenWorld: true,
	},
	{
		Name:        "seu_notices",
		Description: "公开通知与讲座抓取/检索(无需登录)。actions: list(category,keyword,limit), fetch(category,source,limit), sync, sources(keyword), digest(category,limit)。",
		ActionOrder: []string{"list", "fetch", "sync", "sources", "digest"},
		Actions: map[string]string{
			"list":    "seu_notices_list",
			"fetch":   "seu_notices_fetch",
			"sync":    "seu_notices_sync",
			"sources": "seu_notices_sources",
			"digest":  "seu_notices_digest",
		},
		ReadOnly: false, Destructive: false, OpenWorld: true,
	},
	{
		Name:        "seu_portal_repair",
		Description: "办事大厅/报修/评教。actions: portal_apps(keyword), portal_application(name,source), portal_tasks, repair_schema, repair_draft, repair_open, repair_history, repair_detail(code), repair_prepare, evaluation。",
		ActionOrder: []string{"portal_apps", "portal_application", "portal_tasks", "repair_schema", "repair_draft", "repair_open", "repair_history", "repair_detail", "repair_prepare", "evaluation"},
		Actions: map[string]string{
			"portal_apps":        "seu_portal_apps",
			"portal_application": "seu_portal_application",
			"portal_tasks":       "seu_portal_tasks",
			"repair_schema":      "seu_repair_schema",
			"repair_draft":       "seu_repair_draft",
			"repair_open":        "seu_repair_open",
			"repair_history":     "seu_repair_history",
			"repair_detail":      "seu_repair_detail",
			"repair_prepare":     "seu_repair_prepare",
			"evaluation":         "seu_evaluation",
		},
		ReadOnly: false, Destructive: false, OpenWorld: true,
	},
	{
		Name:        "seu_session",
		Description: "环境诊断/登录会话/本地配置与凭据。actions: doctor, login(auto,service), session, logout, services, config_init, config_get, config_set, auth_setup。",
		ActionOrder: []string{"doctor", "login", "session", "logout", "services", "config_init", "config_get", "config_set", "auth_setup"},
		Actions: map[string]string{
			"doctor":      "seu_doctor",
			"login":       "seu_login",
			"session":     "seu_session",
			"logout":      "seu_logout",
			"services":    "seu_services",
			"config_init": "seu_config_init",
			"config_get":  "seu_config_get",
			"config_set":  "seu_config_set",
			"auth_setup":  "seu_auth_setup",
		},
		ReadOnly: false, Destructive: true, OpenWorld: true,
	},
	{
		Name:        "seu_briefing",
		Description: "每日校园简报与命令自检。actions: today(offline,campus,date), schema(command)。",
		ActionOrder: []string{"today", "schema"},
		Actions: map[string]string{
			"today":  "seu_today",
			"schema": "seu_schema",
		},
		ReadOnly: true, OpenWorld: true,
	},
	{
		Name:        "seu_discover",
		Description: "按需查询任意命令完整参数 Schema 或服务目录。actions: schema(command), services(name), catalog(keyword)。",
		ActionOrder: []string{"schema", "services", "catalog"},
		Actions: map[string]string{
			"schema":   "seu_schema",
			"services": "seu_services",
			"catalog":  "seu_catalog",
		},
		ReadOnly: true, OpenWorld: false,
	},
}

func addMCP(root *cobra.Command, commands *registry) {
	var flat bool
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "MCP 工具服务（标准输入输出）",
		Long: `通过标准输入输出（stdio JSON-RPC 2.0）向 AI 助手提供 seu-cli 工具。
默认以 9 个领域分组工具运行（省上下文）；加 --flat 可平铺暴露全部子命令。
Claude Desktop / Cursor / MCP 客户端配置示例：
  {"mcpServers": {"seu-cli": {"command": "seu-cli", "args": ["mcp"]}}}`,
	}
	cmd.Flags().BoolVar(&flat, "flat", false, "以平铺模式暴露全部子命令工具（兼容模式）")
	commands.add(root, cmd, "none", "serve_mcp", func(cmd *cobra.Command, _ []string) (result, error) {
		return result{silent: true}, serveMCPWithMode(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), *commands, flat)
	})
}

func serveMCP(ctx context.Context, input io.Reader, output io.Writer, commands registry) error {
	return serveMCPWithMode(ctx, input, output, commands, true)
}

func serveMCPWithMode(ctx context.Context, input io.Reader, output io.Writer, commands registry, flat bool) error {
	toolIndex := make(map[string]commandSpec, len(commands))
	for _, spec := range commands {
		path := strings.Fields(spec.command.CommandPath())[1:]
		if len(path) > 0 && !(len(path) == 1 && path[0] == "mcp") {
			toolIndex["seu_"+strings.ReplaceAll(strings.Join(path, "_"), "-", "_")] = spec
		}
	}
	groupIndex := make(map[string]mcpGroupDef, len(mcpDomainGroups))
	for _, g := range mcpDomainGroups {
		groupIndex[g.Name] = g
	}
	var toolsList []object
	if flat {
		toolsList = mcpTools(commands)
	} else {
		toolsList = mcpGroupedTools()
	}
	toolsJSON, err := json.Marshal(object{"tools": toolsList})
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	writer := bufio.NewWriter(output)
	defer writer.Flush()
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var request rpcRequest
		rawLine := bytes.TrimPrefix(scanner.Bytes(), []byte{0xEF, 0xBB, 0xBF})
		if err := json.Unmarshal(rawLine, &request); err != nil {
			if err := writeRPC(writer, json.RawMessage("null"), nil, []any{-32700, "Parse error"}); err != nil {
				return err
			}
			continue
		}
		if request.JSONRPC != "2.0" || request.Method == "" {
			if len(request.ID) == 0 {
				continue
			}
			if err := writeRPC(writer, request.ID, nil, []any{-32600, "Invalid Request"}); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(request.Method, "notifications/") && len(request.ID) == 0 {
			continue
		}
		if len(request.ID) == 0 {
			continue
		}
		var value any
		var rpcErr []any
		switch request.Method {
		case "initialize":
			var params struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if len(request.Params) > 0 {
				_ = json.Unmarshal(request.Params, &params)
			}
			version := "2025-03-26"
			if params.ProtocolVersion == "2024-11-05" || params.ProtocolVersion == "2025-03-26" {
				version = params.ProtocolVersion
			}
			instructions := "通过分组工具访问 seu-cli 命令。需要某命令完整参数时调用 seu_discover(action=schema)。"
			if flat {
				instructions = "通过平铺工具访问 seu-cli 命令。需要某命令完整参数时调用 seu_schema。"
			}
			value = object{"protocolVersion": version, "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "seu-cli", "version": Version}, "instructions": instructions}
		case "ping":
			value = object{}
		case "tools/list":
			value = json.RawMessage(toolsJSON)
		case "tools/call":
			value, rpcErr = callMCPTool(ctx, request.Params, toolIndex, groupIndex)
		default:
			rpcErr = []any{-32601, "Method not found"}
		}
		if err := writeRPC(writer, request.ID, value, rpcErr); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func mcpGroupedTools() []object {
	tools := make([]object, 0, len(mcpDomainGroups))
	for _, g := range mcpDomainGroups {
		tools = append(tools, object{
			"name":        g.Name,
			"description": g.Description,
			"inputSchema": object{
				"type":     "object",
				"required": []string{"action"},
				"properties": object{
					"action": object{"type": "string", "enum": g.ActionOrder},
					"params": object{"type": "object", "description": "命令参数键值"},
				},
			},
			"annotations": object{
				"readOnlyHint":    g.ReadOnly,
				"destructiveHint": g.Destructive,
				"openWorldHint":   g.OpenWorld,
			},
		})
	}
	return tools
}

func writeRPC(w *bufio.Writer, id json.RawMessage, result any, rpcErr []any) error {
	reply := object{"jsonrpc": "2.0", "id": id}
	if len(rpcErr) > 0 {
		reply["error"] = object{"code": rpcErr[0], "message": rpcErr[1]}
	} else {
		reply["result"] = result
	}
	line, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	if _, err = w.Write(append(line, '\n')); err != nil {
		return err
	}
	return w.Flush()
}

func mcpTools(commands registry) []object {
	tools := []object{}
	for _, spec := range commands {
		path := strings.Fields(spec.command.CommandPath())[1:]
		if len(path) == 1 && path[0] == "mcp" {
			continue
		}
		name := "seu_" + strings.ReplaceAll(strings.Join(path, "_"), "-", "_")
		props, required := object{}, []string{}
		spec.command.Flags().VisitAll(func(f *pflag.Flag) {
			if f.Hidden || f.Name == "help" || f.Name == "space" || f.Name == "resume" {
				return
			}
			p := flagSchema(f)
			props[f.Name] = mcpProperty(p)
			if p["required"] == true {
				required = append(required, f.Name)
			}
		})
		for _, p := range spec.positionals {
			key, _ := p["name"].(string)
			if key == "" {
				continue
			}
			props[key] = mcpProperty(p)
			if p["required"] == true {
				required = append(required, key)
			}
		}
		schema := object{"type": "object", "properties": props}
		if len(required) > 0 {
			schema["required"] = required
		}
		tools = append(tools, object{"name": name, "description": spec.command.Short, "inputSchema": schema, "annotations": object{"readOnlyHint": spec.effect == "read", "destructiveHint": mcpDestructive(spec.effect), "openWorldHint": spec.authentication != "none"}})
	}
	return tools
}

func mcpDestructive(effect string) bool {
	switch effect {
	case "book_resource", "cancel_booking", "end_browser_session":
		return true
	default:
		return false
	}
}

func mcpProperty(p object) object {
	typ, _ := p["type"].(string)
	if nargs, _ := p["nargs"].(string); nargs == "*" || nargs == "+" {
		typ = "array"
	}
	if typ == "" {
		typ = "string"
	}
	out := object{"type": typ}
	for _, key := range []string{"description", "default"} {
		if v, ok := p[key]; ok {
			out[key] = v
		}
	}
	if typ == "array" {
		out["items"] = object{"type": "string"}
	}
	return out
}

func mcpRecoveryHint(state string) object {
	switch state {
	case "login_required", "login_pending":
		return object{"action": "login", "command": "seu-cli login", "reason": "需要校园统一认证登录会话"}
	case "credential_missing", "credential_unreadable":
		return object{"action": "configure_credentials", "command": "seu-cli auth setup", "reason": "本机钥匙串/凭据管理器缺少或无法读取凭据"}
	case "client_not_running":
		return object{"action": "start_client", "command": "打开数智东南桌面客户端后重试", "reason": "未检测到数智东南运行进程"}
	case "accessibility_denied", "accessibility_not_granted":
		return object{"action": "grant_accessibility", "command": "在系统设置中授予辅助功能权限后重试", "reason": "缺少辅助功能读取权限"}
	case "slot_conflict", "slot_unavailable":
		return object{"action": "choose_alternative_slot", "command": "选择 nearest_free_slots 中的可用时段重试", "reason": "目标时段不可用或已冲突"}
	case "confirm_token_mismatch":
		return object{"action": "rerun_dry_run", "command": "去掉 --confirm 重新预演获取最新 confirm_token", "reason": "确认令牌与当前预约参数不一致"}
	case "browser_timeout", "browser_error":
		return object{"action": "diagnose", "command": "seu-cli doctor", "reason": "浏览器驱动超时或异常，建议先运行诊断"}
	default:
		return object{"action": "diagnose", "command": "seu-cli doctor", "reason": "命令返回非成功状态: " + state}
	}
}

func enrichMCPJSON(raw string) string {
	var body map[string]any
	if json.Unmarshal([]byte(raw), &body) == nil {
		if state, ok := body["state"].(string); ok && state != "" && state != "ok" && state != "dry_run_ready" {
			if _, exists := body["recovery"]; !exists {
				body["recovery"] = mcpRecoveryHint(state)
			}
		}
		if encoded, err := json.Marshal(body); err == nil {
			return string(encoded)
		}
	}
	var compact bytes.Buffer
	if json.Compact(&compact, []byte(raw)) == nil {
		return compact.String()
	}
	return raw
}

func callMCPTool(ctx context.Context, raw json.RawMessage, commands map[string]commandSpec, groups map[string]mcpGroupDef) (any, []any) {
	var p struct {
		Name      string                     `json:"name"`
		Arguments map[string]json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Name == "" {
		return nil, []any{-32602, "Invalid params"}
	}
	targetName := p.Name
	argsMap := p.Arguments
	if group, isGroup := groups[p.Name]; isGroup {
		validActions := strings.Join(group.ActionOrder, ", ")
		rawAction, ok := p.Arguments["action"]
		if !ok {
			return nil, []any{-32602, "Invalid params: missing action (valid actions: " + validActions + ")"}
		}
		var action string
		if json.Unmarshal(rawAction, &action) != nil || action == "" {
			return nil, []any{-32602, "Invalid params: invalid action (valid actions: " + validActions + ")"}
		}
		mapped, ok := group.Actions[action]
		if !ok {
			return nil, []any{-32602, "Invalid params: unknown action " + action + " (valid actions: " + validActions + ")"}
		}
		targetName = mapped
		merged := map[string]json.RawMessage{}
		if defaults, hasDefaults := group.ActionDefaults[action]; hasDefaults {
			for k, v := range defaults {
				if encoded, err := json.Marshal(v); err == nil {
					merged[k] = encoded
				}
			}
		}
		for k, v := range p.Arguments {
			if k != "action" && k != "params" {
				merged[k] = v
			}
		}
		if rawParams, hasParams := p.Arguments["params"]; hasParams && len(rawParams) > 0 && string(rawParams) != "null" {
			var nested map[string]json.RawMessage
			if json.Unmarshal(rawParams, &nested) != nil {
				return nil, []any{-32602, "Invalid params: params must be an object"}
			}
			for k, v := range nested {
				merged[k] = v
			}
		}
		argsMap = merged
	}
	spec, ok := commands[targetName]
	if !ok {
		if targetName == "seu_today" {
			text := enrichMCPJSON(`{"state":"not_implemented","message":"seu-cli today 将在下一阶段接入，可先组合调用 seu_academic / seu_campus / seu_notices"}`)
			return object{"content": []object{{"type": "text", "text": text}}, "isError": true}, nil
		}
		return nil, []any{-32602, "Unknown tool"}
	}
	path := strings.Fields(spec.command.CommandPath())[1:]
	argv := append([]string{}, path...)
	for _, positional := range spec.positionals {
		key, _ := positional["name"].(string)
		value, ok := argsMap[key]
		if !ok {
			continue
		}
		items, _ := positional["nargs"].(string)
		array := items == "*" || items == "+"
		if array {
			var values []string
			if json.Unmarshal(value, &values) != nil {
				var single string
				if json.Unmarshal(value, &single) == nil {
					values = strings.Fields(single)
				} else {
					return nil, []any{-32602, "Invalid params: " + key + " must be a string array or space-separated string"}
				}
			}
			argv = append(argv, values...)
			continue
		}
		var v string
		if json.Unmarshal(value, &v) != nil {
			return nil, []any{-32602, "Invalid params"}
		}
		argv = append(argv, v)
	}
	var argumentErr bool
	spec.command.Flags().VisitAll(func(f *pflag.Flag) {
		if argumentErr || f.Hidden || f.Name == "help" {
			return
		}
		value, ok := argsMap[f.Name]
		if !ok {
			alt := strings.ReplaceAll(f.Name, "-", "_")
			if alt != f.Name {
				value, ok = argsMap[alt]
			}
		}
		if !ok {
			return
		}
		switch f.Value.Type() {
		case "bool":
			var v bool
			if json.Unmarshal(value, &v) != nil {
				argumentErr = true
			} else if v {
				argv = append(argv, "--"+f.Name)
			}
		case "int":
			var n json.Number
			d := json.NewDecoder(strings.NewReader(string(value)))
			d.UseNumber()
			var v any
			if d.Decode(&v) != nil {
				argumentErr = true
				return
			}
			n, _ = v.(json.Number)
			i, e := strconv.ParseInt(string(n), 10, 64)
			if e != nil || strconv.IntSize == 32 && (i < math.MinInt32 || i > math.MaxInt32) {
				argumentErr = true
				return
			}
			argv = append(argv, "--"+f.Name, strconv.FormatInt(i, 10))
		case "stringSlice", "stringArray":
			var values []string
			if json.Unmarshal(value, &values) != nil {
				argumentErr = true
				return
			}
			for _, v := range values {
				argv = append(argv, "--"+f.Name, v)
			}
		default:
			var v string
			if json.Unmarshal(value, &v) != nil {
				argumentErr = true
				return
			}
			argv = append(argv, "--"+f.Name, v)
		}
	})
	if argumentErr {
		return nil, []any{-32602, "Invalid params"}
	}
	knownKeys := map[string]bool{}
	knownList := []string{}
	for _, positional := range spec.positionals {
		if k, _ := positional["name"].(string); k != "" {
			knownKeys[k] = true
			knownList = append(knownList, k)
		}
	}
	spec.command.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" {
			return
		}
		knownKeys[f.Name] = true
		knownKeys[strings.ReplaceAll(f.Name, "-", "_")] = true
		knownList = append(knownList, f.Name)
	})
	var unknownKeys []string
	for k := range argsMap {
		if !knownKeys[k] {
			unknownKeys = append(unknownKeys, k)
		}
	}
	var stdout, stderr strings.Builder
	code := Run(ctx, argv, &stdout, &stderr)
	text := stdout.String()
	if stderr.Len() > 0 {
		if text != "" {
			text += "\n"
		}
		text += stderr.String()
	}
	if text == "" {
		text = fmt.Sprintf("command exited with status %d", code)
	}
	text = enrichMCPJSONWithWarnings(text, unknownKeys, knownList)
	return object{"content": []object{{"type": "text", "text": text}}, "isError": code != 0}, nil
}

func enrichMCPJSONWithWarnings(raw string, unknownKeys, knownKeys []string) string {
	enriched := enrichMCPJSON(raw)
	if len(unknownKeys) == 0 {
		return enriched
	}
	msg := fmt.Sprintf("忽略了未知参数: %s（可用参数: %s）", strings.Join(unknownKeys, ", "), strings.Join(knownKeys, ", "))
	var body map[string]any
	if json.Unmarshal([]byte(enriched), &body) == nil {
		body["warnings"] = []string{msg}
		if encoded, err := json.Marshal(body); err == nil {
			return string(encoded)
		}
	}
	return enriched
}

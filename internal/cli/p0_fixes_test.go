package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFormatUTF8SafeTruncationAndCJKWidth(t *testing.T) {
	longChinese := strings.Repeat("东南大学校园卡充值与财务处缴费说明测试文本", 12)
	trunc := truncateDisplayWidth(longChinese, 120)
	if !utf8.ValidString(trunc) {
		t.Fatalf("truncated string is not valid UTF-8: %x", trunc)
	}
	if displayWidth(trunc) > 120 {
		t.Fatalf("displayWidth exceeded 120: got %d", displayWidth(trunc))
	}
	if !strings.HasSuffix(trunc, "...") {
		t.Fatalf("expected ellipsis suffix: %q", trunc)
	}

	var buf bytes.Buffer
	err := writeHuman(&buf, object{
		"state":   "ok",
		"details": object{"notes": []string{longChinese}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(buf.String()) {
		t.Fatalf("writeHuman produced invalid UTF-8: %x", buf.Bytes())
	}

	var tbl bytes.Buffer
	renderAlignedTable(&tbl, []string{"名称", "值"}, [][]string{
		{"ABC", "1"},
		{"中文名", "2"},
	})
	lines := strings.Split(strings.TrimSpace(tbl.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 table lines, got %d: %q", len(lines), tbl.String())
	}
	idx0 := displayWidth(lines[0][:strings.Index(lines[0], "值")])
	idx1 := displayWidth(lines[1][:strings.Index(lines[1], "1")])
	idx2 := displayWidth(lines[2][:strings.Index(lines[2], "2")])
	if idx0 != idx1 || idx1 != idx2 {
		t.Fatalf("CJK table columns misaligned: %d %d %d\n%s", idx0, idx1, idx2, tbl.String())
	}
}

func TestFormatAllCommandHumanViews(t *testing.T) {
	cases := []struct {
		name     string
		body     object
		contains []string
		absent   []string
	}{
		{
			name: "undergrad_grades",
			body: object{
				"state":   "ok",
				"level":   "undergrad",
				"service": "本科成绩",
				"term":    "2025-2026-3",
				"courses": []object{
					{"term": "2025-2026-3", "course_name": "高等数学", "credits": 4.0, "score": 92, "grade_level": "A", "course_nature": "必修", "study_mode": "初修"},
				},
				"credit_summary": object{"course_count": 1, "passed_count": 1, "total_credits": 4.0, "earned_credits": 4.0},
			},
			contains: []string{"高等数学", "92", "已获 4 / 总修 4 学分", "成绩"},
			absent:   []string{"星期", "周次"},
		},
		{
			name: "undergrad_timetable",
			body: object{
				"state":        "ok",
				"level":        "undergrad",
				"term":         "2025-2026-3",
				"current_week": 6,
				"courses": []object{
					{"course_name": "数据结构", "teacher": "张老师", "location": "教二-201", "weekday": 3, "start_section": 1, "end_section": 2, "weeks_text": "1-16周"},
				},
			},
			contains: []string{"2025-2026-3", "第 6 周", "周三", "第1-2节", "数据结构"},
		},
		{
			name:     "exams_empty",
			body:     object{"state": "ok", "level": "undergrad", "term": "2025-2026-3", "empty": true, "count": 0, "exams": []object{}},
			contains: []string{"当前学期（2025-2026-3）暂无考试安排"},
		},
		{
			name: "notices_fetch",
			body: object{
				"state": "ok",
				"count": 1,
				"items": []object{
					{"date": "2026-12-09", "category": "讲座", "source_name": "教务处", "title": "人工智能前沿讲座", "url": "https://jwc.seu.edu.cn/1.htm"},
				},
				"sources": []object{},
			},
			contains: []string{"人工智能前沿讲座", "https://jwc.seu.edu.cn/1.htm", "教务处"},
			absent:   []string{"电话"},
		},
		{
			name: "notices_list_empty_note",
			body: object{
				"state": "ok", "stored_count": 0, "count": 0, "items": []object{},
				"note": "本地还没有通知，先运行 seu-cli notices sync。",
			},
			contains: []string{"seu-cli notices sync"},
		},
		{
			name: "notices_sources_long_chinese",
			body: object{
				"state": "ok",
				"sources": []object{
					{"id": "jwc", "name": "东南大学教务处本科生院教学通知公告栏", "category": "教务", "url": "https://jwc.seu.edu.cn/21680/list.htm"},
				},
			},
			contains: []string{"东南大学教务处本科生院教学通知公告栏", "https://jwc.seu.edu.cn/21680/list.htm"},
		},
		{
			name: "campus_guide_live",
			body: object{
				"state": "ok", "mode": "live", "section": "hot",
				"items": []object{{"rank": 1, "title": "九龙湖选课攻略", "url": "https://seu.wiki/course"}},
			},
			contains: []string{"九龙湖选课攻略", "https://seu.wiki/course"},
			absent:   []string{"电话"},
		},
		{
			name: "campus_calendar",
			body: object{
				"state": "ok", "mode": "http", "year": "2026-2027", "title": "东南大学2026-2027学年校历",
				"source": "https://jwc.seu.edu.cn/xl/list.htm",
				"attachments": []object{
					{"name": "东南大学2026-2027学年校历.jpg", "url": "https://jwc.seu.edu.cn/_upload/a.jpg"},
				},
			},
			contains: []string{"东南大学2026-2027学年校历.jpg", "https://jwc.seu.edu.cn/_upload/a.jpg"},
		},
		{
			name: "campus_shuttle",
			body: object{
				"state": "ok",
				"live_entry": object{"name": "数智东南 → 云游东南 → 接驳车", "note": "实时到站信息以官方入口为准"},
				"public_sources": []object{{"name": "迎新网接驳车公告", "url": "https://yingxin.seu.edu.cn/27756/list.htm"}},
			},
			contains: []string{"数智东南 → 云游东南 → 接驳车", "https://yingxin.seu.edu.cn/27756/list.htm"},
		},
		{
			name: "portal_apps_string_slice",
			body: object{"state": "ok", "services": []string{"本科课表", "我的成绩"}},
			contains: []string{"本科课表", "我的成绩"},
		},
		{
			name: "services_list",
			body: object{
				"state": "ok", "scope": "registered_services",
				"services": []object{{"name": "校园卡", "state": "cli_available", "commands": []string{"seu-cli balance card"}, "note": "查询余额"}},
			},
			contains: []string{"校园卡", "seu-cli balance card", "查询余额"},
		},
		{
			name: "booking_preview_confirm_cmd",
			body: object{
				"state": "dry_run_ready", "service": bookingServiceSports, "action": "book", "dry_run": true,
				"confirm_token": "abcdef123456",
				"booking_preview": object{
					"service": bookingServiceSports, "action": "book", "dry_run": true,
					"payload": object{"resource": "九龙湖乒乓球馆", "date": "2026-12-11", "start": "14:00", "end": "15:00"},
				},
				"notes": []string{"预演完成"},
			},
			contains: []string{"九龙湖乒乓球馆", "14:00", "15:00", "--confirm --confirm-token abcdef123456"},
		},
		{
			name: "doctor_chrome_ignores_ego",
			body: object{
				"state":           "ok",
				"ego_browser":     object{"state": "not_found"},
				"seu_campus":      object{"state": "client_not_running"},
				"browser_backend": object{"active": "chrome", "chrome": object{"found": true, "path": "/Applications/Chrome"}, "node": object{"found": true, "path": "/usr/local/bin/node"}},
			},
			contains: []string{"已自动使用 Chrome，可忽略", "桌面客户端未运行"},
		},
		{
			name: "official_guide_hides_internal_fields",
			body: object{
				"state": "ok", "auth": "none", "effect": "read", "scope": "official_entry_guide",
				"entry": "数智东南 → 我的奖勤助贷",
				"modules": []object{{"name": "奖学金", "guidance": "查看评选通知"}},
			},
			contains: []string{"数智东南 → 我的奖勤助贷", "奖学金"},
			absent:   []string{"official_entry_guide", "effect:"},
		},
		{
			name: "recharge_guide_steps",
			body: object{
				"state": "ok", "recharge_entry": rechargeEntry, "amount_yuan": "100.00",
				"steps": []string{"第一步打开慧新E校", "第二步输入金额", "第三步微信确认"},
				"ascii_card": "+-- CARD --+\n| test     |\n+----------+",
			},
			contains: []string{"1. 第一步打开慧新E校", "3. 第三步微信确认", "+-- CARD --+"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := writeHuman(&buf, tc.body); err != nil {
				t.Fatal(err)
			}
			out := buf.String()
			if !utf8.ValidString(out) {
				t.Fatalf("invalid UTF-8 in %s output: %x", tc.name, buf.Bytes())
			}
			for _, want := range tc.contains {
				if !strings.Contains(out, want) {
					t.Errorf("%s: missing %q in output:\n%s", tc.name, want, out)
				}
			}
			for _, bad := range tc.absent {
				if strings.Contains(out, bad) {
					t.Errorf("%s: unexpected %q in output:\n%s", tc.name, bad, out)
				}
			}
		})
	}
}

func TestMCPGroupedAllActionsResolveToValidTools(t *testing.T) {
	cmd := newRoot()
	var stdout, stderr strings.Builder
	cmd.SetArgs([]string{"mcp", "--flat"})
	cmd.SetIn(strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\",\"params\":{\"protocolVersion\":\"2025-03-26\"}}\n{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/list\"}\n"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("execute mcp --flat: %v (%s)", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d: %s", len(lines), stdout.String())
	}
	if !strings.Contains(lines[0], "seu_schema") || strings.Contains(lines[0], "seu_discover") {
		t.Fatalf("flat initialize instructions wrong: %s", lines[0])
	}
	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatal(err)
	}
	registered := map[string]bool{}
	for _, tool := range listResp.Result.Tools {
		registered[tool.Name] = true
	}

	for _, g := range mcpDomainGroups {
		if len(g.ActionOrder) != len(g.Actions) {
			t.Errorf("group %s ActionOrder (%d) != Actions (%d)", g.Name, len(g.ActionOrder), len(g.Actions))
		}
		for _, act := range g.ActionOrder {
			target, ok := g.Actions[act]
			if !ok {
				t.Errorf("group %s action %q in ActionOrder missing from Actions", g.Name, act)
				continue
			}
			if !registered[target] {
				t.Errorf("group %s action %q maps to unregistered tool %q", g.Name, act, target)
			}
		}
		if g.Name == "seu_card_finance" || g.Name == "seu_notices" || g.Name == "seu_portal_repair" {
			if g.ReadOnly {
				t.Errorf("group %s must not claim readOnlyHint=true", g.Name)
			}
		}
		if g.Name == "seu_briefing" && strings.Contains(g.Description, "near") {
			t.Errorf("seu_briefing still contains stale param near: %s", g.Description)
		}
	}

	cmd2 := newRoot()
	var out2, err2 strings.Builder
	req2 := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"seu_discover","arguments":{"action":"services"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"seu_academic","arguments":{"action":"degree_progress"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"seu_portal_repair","arguments":{"action":"repair_schema"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"seu_session","arguments":{"action":"config_get"}}}`,
	}, "\n") + "\n"
	cmd2.SetArgs([]string{"mcp"})
	cmd2.SetIn(strings.NewReader(req2))
	cmd2.SetOut(&out2)
	cmd2.SetErr(&err2)
	if err := cmd2.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("execute grouped mcp: %v (%s)", err, err2.String())
	}
	for i, line := range strings.Split(strings.TrimSpace(out2.String()), "\n") {
		var resp map[string]any
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("line %d invalid json: %v", i, err)
		}
		if resp["error"] != nil {
			t.Fatalf("line %d returned RPC error: %s", i, line)
		}
	}
}

func TestUndergradTermSupportsTerm3(t *testing.T) {
	for _, valid := range []string{"2025-2026-1", "2025-2026-2", "2025-2026-3"} {
		if err := validateTermFlag(valid); err != nil {
			t.Fatalf("expected %q to be valid, got %v", valid, err)
		}
	}
	for _, invalid := range []string{"2025-2026-0", "2025-2026-4", "2025-2026"} {
		if err := validateTermFlag(invalid); err == nil {
			t.Fatalf("expected %q to be rejected", invalid)
		}
	}
}

func TestBalanceCardAndRechargeAlertFallbackToRechargeStatus(t *testing.T) {
	bin := t.TempDir()
	installBrowserHook(t, stubSpec{
		Kind: "browser",
		Rules: []stubRule{
			{ContainsLine: `"account":"card"`, Reply: `{"state":"unavailable","accounts":{"card":{"state":"card_entry_unavailable"}}}`},
			{ContainsLine: `"command":"status"`, Reply: `{"state":"ok","card_balance":{"amount":"36.50","unit":"元"}}`},
		},
		Default: stubRule{Reply: `{"state":"finished"}`},
	})
	t.Setenv("PATH", bin)
	t.Setenv("SEU_CLI_BROWSER", "")

	bal := readResult(t, 0, "balance", "card")
	if bal["state"] != "ok" {
		t.Fatalf("expected fallback balance card ok, got %v", bal)
	}
	card := bal["accounts"].(map[string]any)["card"].(map[string]any)
	if card["amount"] != "36.50" || card["fallback"] != "recharge_status" {
		t.Fatalf("unexpected fallback card account: %v", card)
	}

	alert := readResult(t, 0, "recharge", "alert", "--threshold", "50")
	if alert["state"] != "below_threshold" || alert["balance"] != "36.50" || alert["below_threshold"] != true {
		t.Fatalf("unexpected fallback alert: %v", alert)
	}
}

func TestClassroomsFind421AndFailureHints(t *testing.T) {
	bin := t.TempDir()
	installBrowserHook(t, stubSpec{
		Kind: "browser",
		Rules: []stubRule{
			{ContainsLine: `"campus":"九龙湖"`, Reply: `{"state":"response_unverified","status":421}`},
		},
		Default: stubRule{Reply: `{"state":"grant_ambiguous"}`},
	})
	t.Setenv("PATH", bin)
	t.Setenv("SEU_CLI_BROWSER", "")

	cf := readResult(t, 1, "classrooms", "find", "--campus", "九龙湖")
	if cf["reason"] != "campus_network_required" || !strings.Contains(fmtSprint(cf["hint"]), "VPN") {
		t.Fatalf("expected 421 VPN hint on classrooms find, got %v", cf)
	}

	ev := readResult(t, 1, "evaluation")
	if ev["state"] != "grant_ambiguous" || !strings.Contains(fmtSprint(ev["hint"]), "身份授权组") {
		t.Fatalf("expected grant_ambiguous Chinese hint on evaluation, got %v", ev)
	}
}

func fmtSprint(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func TestActivitiesSanitizesMyActivitiesPII(t *testing.T) {
	replyWithPII := strings.Replace(
		activitiesOkReply,
		`"rows": [{"hd": {"mc": "测试活动"}}]`,
		`"rows": [{"hd": {"mc": "测试志愿活动"}, "xh": "213999999", "xm": "测试姓名", "xsjbxx": {"sfzh": "110101200001011234"}, "sjh": "13800138000", "dzxx": "a@seu.edu.cn"}]`,
		1,
	)
	if replyWithPII == activitiesOkReply {
		t.Fatal("failed to inject synthetic PII into activitiesOkReply")
	}
	bin := t.TempDir()
	installBrowserHook(t, stubSpec{
		Kind:    "browser",
		Default: stubRule{Reply: strings.ReplaceAll(replyWithPII, "\n", " ")},
	})
	t.Setenv("PATH", bin)
	t.Setenv("SEU_CLI_BROWSER", "")

	got := readResult(t, 0, "activities")
	encoded, _ := json.Marshal(got)
	text := string(encoded)
	for _, secret := range []string{"213999999", "测试姓名", "xsjbxx", "13800138000", "a@seu.edu.cn", "110101200001011234"} {
		if strings.Contains(text, secret) {
			t.Fatalf("PII %q leaked in activities output: %s", secret, text)
		}
	}
	if !strings.Contains(text, "测试志愿活动") {
		t.Fatalf("non-PII activity field dropped: %s", text)
	}
}

func TestSchemaConfigSetRequiredAndHelpConsistency(t *testing.T) {
	s := readResult(t, 0, "schema", "config", "set")
	params := s["parameters"].([]any)
	reqCount := 0
	for _, pRaw := range params {
		p := pRaw.(map[string]any)
		if p["name"] == "key" || p["name"] == "value" {
			if p["required"] != true {
				t.Fatalf("config set param %q must be required=true: %v", p["name"], p)
			}
			reqCount++
		}
	}
	if reqCount != 2 {
		t.Fatalf("expected 2 required params on config set, got %d", reqCount)
	}
}

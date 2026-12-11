package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBookingCommandSchemas(t *testing.T) {
	cases := []struct {
		args   []string
		effect string
		want   map[string]string
	}{
		{[]string{"library", "book"}, "book_resource", map[string]string{"campus": "string", "area": "string", "room": "string", "date": "string", "start": "string", "end": "string", "confirm": "boolean", "space": "integer", "resume": "boolean"}},
		{[]string{"library", "cancel"}, "cancel_booking", map[string]string{"id": "string", "confirm": "boolean", "space": "integer", "resume": "boolean"}},
		{[]string{"sports", "book"}, "book_resource", map[string]string{"resource": "string", "date": "string", "start": "string", "end": "string", "confirm": "boolean"}},
		{[]string{"sports", "cancel"}, "cancel_booking", map[string]string{"id": "string", "confirm": "boolean"}},
		{[]string{"classrooms", "find"}, "read", map[string]string{"campus": "string", "socket": "boolean", "seats": "integer", "limit": "integer"}},
		{[]string{"classrooms", "book"}, "book_resource", map[string]string{"campus": "string", "building": "string", "room": "string", "reason": "string", "confirm": "boolean"}},
		{[]string{"activities", "book"}, "book_resource", map[string]string{"id": "string", "confirm": "boolean", "space": "integer", "resume": "boolean"}},
	}
	for _, test := range cases {
		t.Run(strings.Join(test.args, "/"), func(t *testing.T) {
			schema := readResult(t, 0, append([]string{"schema"}, test.args...)...)
			if schema["effect"] != test.effect || schema["authentication"] != "browser_session" {
				t.Fatalf("metadata: %v", schema)
			}
			flags := map[string]object{}
			for _, raw := range schema["parameters"].([]any) {
				parameter := object(raw.(map[string]any))
				flags[parameter["name"].(string)] = parameter
			}
			for name, kind := range test.want {
				if flags[name]["type"] != kind {
					t.Errorf("--%s schema = %v, want %s", name, flags[name], kind)
				}
			}
			if flags["space"] != nil && flags["space"]["default"] != nil {
				t.Errorf("space default must be null: %v", flags["space"])
			}
		})
	}
}

func TestBookingDryRunRunsOnlyReadonlyPreflight(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "browser-input")
	installBrowserHook(t, stubSpec{Kind: "browser", RecordFile: record, Append: true, Default: stubRule{Reply: `{"state":"rooms_unverified"}`}})
	t.Setenv("PATH", dir)
	code, output, stderr := invoke("library", "book", "--campus", "九龙湖校区", "--area", "研修间", "--room", "101", "--date", "2026-12-09", "--start", "09:00", "--end", "10:00", "--check-live")
	if code != 0 || stderr != "" {
		t.Fatalf("status %d, output %q, stderr %q", code, output, stderr)
	}
	input, err := os.ReadFile(record)
	if err != nil || strings.Contains(string(input), `"request"`) {
		t.Fatalf("dry-run reached booking.js input: %q, %v", input, err)
	}
	data := readResult(t, 0, "library", "book", "--campus", "九龙湖校区", "--area", "研修间", "--room", "101", "--date", "2026-12-09", "--start", "09:00", "--end", "10:00")
	if data["state"] != "dry_run_ready" || data["dry_run"] != true || data["message"] != "请加 --confirm 确认提交预约" {
		t.Fatal(data)
	}
	preview := object(data["booking_preview"].(map[string]any))
	if preview["service"] != bookingServiceLibrary || preview["action"] != "book" || preview["dry_run"] != true {
		t.Fatal(preview)
	}
}

func TestBookingEveryNewCommandDefaultsToDryRun(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "browser-input")
	installBrowserHook(t, stubSpec{Kind: "browser", RecordFile: record, Append: true, Default: stubRule{Reply: `{"state":"browser_error"}`}})
	t.Setenv("PATH", dir)
	cases := [][]string{
		{"library", "book", "--campus", "甲", "--area", "乙", "--room", "101", "--date", "2026-12-09", "--start", "09:00", "--end", "10:00"},
		{"library", "cancel", "--id", "R-1"},
		{"sports", "book", "--resource", "馆1", "--date", "2026-12-09", "--start", "09:00", "--end", "10:00"},
		{"sports", "cancel", "--id", "R-2"},
		{"classrooms", "book", "--campus", "甲", "--building", "乙", "--room", "101", "--date", "2026-12-09", "--start", "09:00", "--end", "10:00", "--reason", "自习"},
		{"activities", "book", "--id", "A-1"},
	}
	for _, args := range cases {
		code, output, stderr := invoke(args...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v returned %d, %q", args, code, stderr)
		}
		var data object
		if err := json.Unmarshal([]byte(output), &data); err != nil {
			t.Fatalf("%v returned invalid JSON: %q", args, output)
		}
		if data["state"] != "dry_run_ready" || data["dry_run"] != true {
			t.Fatalf("%v was not a dry run: %v", args, data)
		}
	}
	if _, err := os.Stat(record); err == nil {
		input, _ := os.ReadFile(record)
		t.Fatalf("offline dry-run should not invoke browser at all: %q", input)
	}
}

func TestBookingConfirmFailsClosedAndSanitizes(t *testing.T) {
	stubClassroomsBrowser(t, `{"state":"booked","cookie":"session=secret","phone":"13800138000"}`)
	data := readResult(t, 1, "activities", "book", "--id", "A-12", "--confirm")
	if data["state"] != "booking_unverified" {
		t.Fatal(data)
	}
	encoded := strings.ToLower(strings.TrimSpace(string(mustBookingJSON(data))))
	for _, secret := range []string{"cookie", "session=secret", "13800138000"} {
		if strings.Contains(encoded, secret) {
			t.Fatalf("sensitive field leaked: %s", encoded)
		}
	}
}

func TestBookingUsageValidation(t *testing.T) {
	cases := [][]string{
		{"library", "book", "--campus", "甲", "--area", "乙", "--room", "101", "--date", "2026-02-30", "--start", "09:00", "--end", "10:00"},
		{"sports", "book", "--resource", "场地", "--date", "2026-12-09", "--start", "9:00", "--end", "10:00"},
		{"sports", "book", "--resource", "场地", "--date", "2026-12-09", "--start", "10:00", "--end", "09:00"},
		{"activities", "book"},
		{"library", "cancel", "--id", "secret ticket=abc"},
	}
	for _, args := range cases {
		code, output, _ := invoke(args...)
		if code != 2 || output != "" {
			t.Errorf("args %v returned %d and %q", args, code, output)
		}
	}
}

func TestBookingFilterFreeClassrooms(t *testing.T) {
	rows := []object{
		{"classroom_code": "B2", "classroom_name": "Beta 201", "building_name": "Beta", "seats": "80", "outlets": float64(1), "occupancy": []object{{"start": "10:00", "end": "11:00"}}},
		{"classroom_code": "A1", "classroom_name": "Alpha 101", "building_name": "Alpha", "seats": "60", "outlets": float64(2), "occupancy": []object{{"start": "08:00", "end": "09:00"}}},
		{"classroom_code": "A2", "classroom_name": "Alpha 102", "building_name": "Alpha", "seats": "80", "outlets": float64(0), "occupancy": []object{}},
		{"classroom_code": "A3", "classroom_name": "Alpha 103", "building_name": "Alpha", "seats": "70", "outlets": float64(1), "occupancy": []object{}},
	}
	got := filterFreeClassrooms(rows, "09:00", "10:00", 60, false, 0)
	if len(got) != 4 || got[0]["classroom_code"] != "A1" || got[1]["classroom_code"] != "A3" || got[2]["classroom_code"] != "A2" || got[3]["classroom_code"] != "B2" {
		t.Fatalf("boundary-touch and sort: %v", got)
	}
	if len(filterFreeClassrooms(rows, "09:30", "10:30", 0, false, 0)) != 3 {
		t.Fatal("partial overlap was not excluded")
	}
	filtered := filterFreeClassrooms(rows, "09:00", "10:00", 70, true, 1)
	if len(filtered) != 1 || filtered[0]["classroom_code"] != "A3" {
		t.Fatalf("seat/socket/limit: %v", filtered)
	}
	if len(filterFreeClassrooms(rows, "10:00", "09:00", 0, false, 0)) != 0 {
		t.Fatal("invalid window accepted")
	}
}

func TestBookingStaticGuardAndReadonlyFiles(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("browser", "booking.js"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, forbidden := range []string{"setInterval", "setTimeout", "while (", "for (;;)"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("booking.js contains polling marker %q", forbidden)
		}
	}
	for _, forbidden := range []string{"cookie", "ticket", "phone", "手机号", "身份证"} {
		if strings.Contains(strings.ToLower(text), strings.ToLower(forbidden)) {
			t.Fatalf("booking.js mentions sensitive field %q", forbidden)
		}
	}
	for _, name := range []string{"library.js", "sports.js", "classrooms.js", "activities.js"} {
		roBytes, err := os.ReadFile(filepath.Join("browser", name))
		if err != nil {
			t.Fatal(err)
		}
		roText := string(roBytes)
		for _, writeMarker := range []string{
			".submit(", "mutation ", "saveAppointmentInformation",
			"deleteAppointmentInformation", "updateAppointmentInformation",
			"booking_preview", "confirm_token",
		} {
			if strings.Contains(roText, writeMarker) {
				t.Fatalf("read-only script %s contains write/booking marker %q", name, writeMarker)
			}
		}
	}
}

func mustBookingJSON(value any) []byte { encoded, _ := json.Marshal(value); return encoded }

func TestBookingHardeningConflictLoginCancelTimetableAndToken(t *testing.T) {
	cancelData := readResult(t, 0, "library", "cancel", "--id", "R-9")
	if cancelData["state"] != "dry_run_ready" || cancelData["message"] != "请加 --confirm 确认取消预约" {
		t.Fatalf("unexpected cancel preview: %v", cancelData)
	}
	tok, _ := cancelData["confirm_token"].(string)
	if len(tok) != 12 {
		t.Fatalf("expected 12-char confirm_token, got %q", tok)
	}

	mismatch := readResult(t, 1, "library", "cancel", "--id", "R-9", "--confirm", "--confirm-token", "000000000000")
	if mismatch["state"] != "confirm_token_mismatch" {
		t.Fatalf("expected confirm_token_mismatch, got %v", mismatch)
	}

	installBrowserHook(t, stubSpec{Kind: "browser", Default: stubRule{Reply: `{"state":"login_required","space":5}`}})
	loginReq := readResult(t, 1, "library", "book", "--campus", "九龙湖", "--area", "A", "--room", "101", "--date", "2026-12-10", "--start", "09:00", "--end", "10:00", "--check-live")
	if loginReq["state"] != "login_required" {
		t.Fatalf("expected honest login_required, got %v", loginReq)
	}

	ttFile := filepath.Join(t.TempDir(), "tt.json")
	if err := os.WriteFile(ttFile, []byte(`{"courses":[{"course_name":"模拟高等数学","location":"教一-101","weekday":4,"start_section":1,"end_section":2}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	withTT := readResult(t, 0, "library", "book", "--campus", "九龙湖", "--area", "A", "--room", "101", "--date", "2026-12-10", "--start", "09:00", "--end", "10:00", "--timetable-file", ttFile)
	conflicts, ok := withTT["timetable_conflicts"].([]any)
	if !ok || len(conflicts) != 1 {
		t.Fatalf("expected 1 timetable conflict, got %v", withTT)
	}
}
func TestSportsBookingReplyAndJSContract(t *testing.T) {
	req := bookingRequest{Service: bookingServiceSports, Action: "book", Resource: "九龙湖羽毛球馆", Date: "2026-12-11", Start: "18:00", End: "19:00"}
	booked := bookingReply(req, browserReply{
		"state":          []byte(`"booked"`),
		"appointment_id": []byte(`"APT-123"`),
		"audit_status":   []byte(`"2"`),
		"needs_followup": []byte(`true`),
		"messages":       []byte(`["预约成功"]`),
	})
	if booked.code != 0 {
		t.Fatalf("expected code 0, got %d", booked.code)
	}
	bbody := booked.body.(object)
	if bbody["state"] != "booked" || bbody["appointment_id"] != "APT-123" || bbody["needs_followup"] != true {
		t.Fatalf("unexpected booked body: %v", bbody)
	}

	captcha := bookingReply(req, browserReply{"state": []byte(`"captcha_required"`), "space": []byte(`7`)})
	if captcha.code != 1 || captcha.body.(object)["state"] != "captcha_required" || captcha.body.(object)["space"] != 7 {
		t.Fatalf("unexpected captcha body: %v", captcha)
	}

	// Verify browser/booking.js contract in node:vm without real network calls.
	src, err := os.ReadFile(filepath.Join("browser", "booking.js"))
	if err != nil {
		t.Fatal(err)
	}
	jsHarness := `
const vm = require("node:vm");
async function runCase(req, mockGql) {
  let handedOff = false;
  let emitted = null;
  const store = { "oidc.user:test": JSON.stringify({ access_token: "tok", profile: { account: "213000", name: "测试", deptCode: "01" } }) };
  const page = {
    goto: async () => {},
    evaluate: async (fn, arg) => await fn(arg),
  };
  const task = { spaceId: 1, pages: async () => [page], handOff: async () => { handedOff = true; } };
  const ctx = {
    input: { request: req },
    open: async () => false,
    atLogin: async () => false,
    lookupTask: async () => ({ task, newSpace: false }),
    location: { origin: "https://dndxyyg.seu.edu.cn", pathname: "/yy-sys/pc/home", href: "https://dndxyyg.seu.edu.cn/yy-sys/pc/home" },
    localStorage: { length: 1, key: i => Object.keys(store)[i] || null, getItem: k => store[k] || null },
    fetch: async (url, opts) => {
      const body = JSON.parse(opts.body);
      const reply = await mockGql(body.query, body.variables);
      return { status: 200, ok: true, json: async () => reply };
    },
    console: { log: line => { if (line.startsWith("SEU_CLI_RESULT ")) emitted = JSON.parse(line.slice(15)); } },
    JSON, Object, Array, String, Number, Boolean, Date, RegExp, Promise,
  };
  vm.runInNewContext("(async () => {" + process.env.BOOKING_SRC + "})()", ctx);
  await new Promise(r => setTimeout(r, 40));
  return { emitted, handedOff };
}
(async () => {
  const mk = (overrides={}) => async (q) => {
    if (q.includes("findResourcesAllByAccount")) return { data: { findResourcesAllByAccount: [{ id: "r1", resources_name: "九龙湖羽毛球馆" }] } };
    if (q.includes("findResourcesTimeSlotByResourcesIdAndDate")) return { data: { findResourcesTimeSlotByResourcesIdAndDate: [{ id: "s1", kssj: "18:00", jssj: "19:00", canAppointmentNumber: 1 }] } };
    if (q.includes("checkResourceTimeSlotCapacity")) return overrides.cap || { data: { checkResourceTimeSlotCapacity: { code: "0", messages: [] } } };
    if (q.includes("saveAppointmentInformationAll")) return overrides.save || { data: { saveAppointmentInformationAll: { code: "0", appointmentId: "APT-9", auditStatus: "2", messages: ["成功"] } } };
    if (q.includes("updateAppointmentInformationState")) return overrides.cancel || { data: { updateAppointmentInformationState: { errcode: "0", msg: "ok" } } };
    throw new Error("unexpected query: " + q);
  };
  const r1 = await runCase({ service: "体育场馆", action: "book", resource: "九龙湖羽毛球馆", date: "2026-12-11", start: "18:00", end: "19:00", confirm: true }, mk());
  if (r1.emitted?.state !== "booked" || r1.emitted?.appointment_id !== "APT-9") throw new Error("book failed: " + JSON.stringify(r1));
  const r2 = await runCase({ service: "体育场馆", action: "book", resource: "九龙湖羽毛球馆", date: "2026-12-11", start: "18:00", end: "19:00", confirm: true }, mk({ cap: { data: { checkResourceTimeSlotCapacity: { code: "1", messages: ["已约满"] } } } }));
  if (r2.emitted?.state !== "slot_unavailable") throw new Error("slot_unavailable failed: " + JSON.stringify(r2));
  const r3 = await runCase({ service: "体育场馆", action: "book", resource: "九龙湖羽毛球馆", date: "2026-12-11", start: "18:00", end: "19:00", confirm: true }, mk({ save: { data: { saveAppointmentInformationAll: { code: "-1", messages: ["请输入验证码"] } } } }));
  if (r3.emitted?.state !== "captcha_required" || !r3.handedOff) throw new Error("captcha failed: " + JSON.stringify(r3));
  const r4 = await runCase({ service: "体育场馆", action: "cancel", id: "APT-9", reason: "改期", confirm: true }, mk());
  if (r4.emitted?.state !== "cancelled" || r4.emitted?.appointment_id !== "APT-9") throw new Error("cancel failed: " + JSON.stringify(r4));
  console.log("JS_CONTRACT_OK");
})().catch(e => { console.error(e); process.exit(1); });
`
	cmd := exec.Command("node", "-e", jsHarness)
	cmd.Env = append(os.Environ(), "BOOKING_SRC="+string(src))
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "JS_CONTRACT_OK") {
		t.Fatalf("booking.js contract test failed: err=%v out=%s", err, string(out))
	}
}

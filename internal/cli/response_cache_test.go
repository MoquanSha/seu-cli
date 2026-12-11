package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func installCountingBrowserHook(t *testing.T, replyFn func(call int, input object) string) *int {
	t.Helper()
	prev := callBrowserHook
	calls := 0
	callBrowserHook = func(_ context.Context, _ string, input object, _ time.Duration) (browserReply, error) {
		calls++
		raw := replyFn(calls, input)
		var out browserReply
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, err
		}
		return out, nil
	}
	t.Cleanup(func() {
		callBrowserHook = prev
	})
	return &calls
}

func TestResponseCacheMissHitAndRefresh(t *testing.T) {
	cacheDir := t.TempDir()
	profileFile := filepath.Join(t.TempDir(), "profile.json")
	t.Setenv("SEU_CLI_CACHE_DIR", cacheDir)
	t.Setenv("SEU_CLI_PROFILE_FILE", profileFile)

	currentCourse := "高等数学A"
	calls := installCountingBrowserHook(t, func(_ int, _ object) string {
		return `{"state":"ok","level":"undergrad","term":"2026-2027-1","exams":[{"course_name":"` + currentCourse + `","course_code":"MATH101","exam_name":"期末考试","date":"2027-01-10","time":"09:00-11:00","location":"教一-101","seat":"12","teacher":"模拟监考","credits":4}],"space":42}`
	})

	// 1. Cache miss -> live fetch (1 browser call)
	first := readResult(t, 0, "academic", "exams")
	if *calls != 1 || first["state"] != "ok" || first["count"] != float64(1) {
		t.Fatalf("first run: calls=%d body=%v", *calls, first)
	}

	// 2. Cache hit (even with --level auto resolving via cached profile level) -> still 1 browser call, and transient "space" is stripped
	currentCourse = "高等数学B"
	second := readResult(t, 0, "academic", "exams")
	if *calls != 1 {
		t.Fatalf("expected cache hit with 1 browser call, got %d", *calls)
	}
	if _, hasSpace := second["space"]; hasSpace {
		t.Fatalf("expected cached response to strip transient space field: %v", second)
	}
	exam0 := second["exams"].([]any)[0].(map[string]any)
	if exam0["course_name"] != "高等数学A" {
		t.Fatalf("expected cached course 高等数学A, got %v", exam0)
	}

	// 3. --refresh bypasses cache and updates stored value
	refreshed := readResult(t, 0, "academic", "exams", "--refresh")
	if *calls != 2 {
		t.Fatalf("expected --refresh to trigger 2nd browser call, got %d", *calls)
	}
	examRefreshed := refreshed["exams"].([]any)[0].(map[string]any)
	if examRefreshed["course_name"] != "高等数学B" {
		t.Fatalf("expected refreshed course 高等数学B, got %v", examRefreshed)
	}

	// 4. Subsequent normal read hits the newly updated cache
	afterRefresh := readResult(t, 0, "academic", "exams")
	if *calls != 2 {
		t.Fatalf("expected post-refresh cache hit with 2 calls, got %d", *calls)
	}
	if afterRefresh["exams"].([]any)[0].(map[string]any)["course_name"] != "高等数学B" {
		t.Fatalf("expected updated cache entry, got %v", afterRefresh)
	}
}

func TestTimetableSharedCacheWithDayFilter(t *testing.T) {
	t.Setenv("SEU_CLI_CACHE_DIR", t.TempDir())
	t.Setenv("SEU_CLI_PROFILE_FILE", filepath.Join(t.TempDir(), "profile.json"))
	t.Setenv("SEU_CLI_TIMETABLE_CACHE", filepath.Join(t.TempDir(), "timetable-cache.json"))

	calls := installCountingBrowserHook(t, func(_ int, _ object) string {
		return `{"state":"ok","level":"undergrad","term":"2026-2027-1","current_week":5,"query_week":5,"courses":[` +
			`{"course_name":"周一线性代数","course_code":"MATH102","teacher":"教师甲","location":"教一-101","weekday":1,"start_section":1,"end_section":2,"weeks_text":"1-16周","class_id":"C1"},` +
			`{"course_name":"周二大学物理","course_code":"PHYS101","teacher":"教师乙","location":"教二-202","weekday":2,"start_section":3,"end_section":4,"weeks_text":"1-16周","class_id":"C2"}` +
			`]}`
	})

	// Run 1 with --day 周一 populates the full-week pre-dayFilter cache and returns Monday only.
	mon := readResult(t, 0, "academic", "timetable", "--day", "周一")
	if *calls != 1 || mon["count"] != float64(1) || mon["day_filter"] != "周一" {
		t.Fatalf("monday run: calls=%d body=%v", *calls, mon)
	}
	if mon["courses"].([]any)[0].(map[string]any)["course_name"] != "周一线性代数" {
		t.Fatalf("unexpected monday courses: %v", mon["courses"])
	}

	// Run 2 with --day 周二 hits the same 24h cache (0 new browser calls!) and filters JSON-deserialized courses to Tuesday.
	tue := readResult(t, 0, "academic", "timetable", "--day", "周二")
	if *calls != 1 || tue["count"] != float64(1) || tue["day_filter"] != "周二" {
		t.Fatalf("tuesday cached run: calls=%d body=%v", *calls, tue)
	}
	if tue["courses"].([]any)[0].(map[string]any)["course_name"] != "周二大学物理" {
		t.Fatalf("unexpected tuesday courses: %v", tue["courses"])
	}

	// Run 3 with --day 周三 hits cache and reports empty accurately.
	wed := readResult(t, 0, "academic", "timetable", "--day", "周三")
	if *calls != 1 || wed["count"] != float64(0) || wed["empty"] != true || wed["day_filter"] != "周三" {
		t.Fatalf("wednesday cached run: calls=%d body=%v", *calls, wed)
	}

	// Run 4 without --day hits cache and returns the full week (2 courses).
	all := readResult(t, 0, "academic", "timetable")
	if *calls != 1 || all["count"] != float64(2) || all["empty"] != false {
		t.Fatalf("full week cached run: calls=%d body=%v", *calls, all)
	}
}

func TestGradesSportsAndCalendarCachePolicies(t *testing.T) {
	t.Setenv("SEU_CLI_CACHE_DIR", t.TempDir())
	t.Setenv("SEU_CLI_PROFILE_FILE", filepath.Join(t.TempDir(), "profile.json"))

	// 1. Grades caches per (level, term)
	gradeCalls := installCountingBrowserHook(t, func(_ int, _ object) string {
		return `{"state":"ok","level":"undergrad","term":"2026-2027-1","courses":[{"term":"2026-2027-1","course_name":"高等数学","course_code":"MATH101","credits":4,"score":92,"grade_level":"A","course_nature":"必修","course_category":"学科基础","study_mode":"初修","passed":true}]}`
	})
	_ = readResult(t, 0, "grades", "--level", "undergrad", "--term", "2026-2027-1")
	_ = readResult(t, 0, "grades", "--level", "undergrad", "--term", "2026-2027-1")
	if *gradeCalls != 1 {
		t.Fatalf("expected grades cache hit, got %d calls", *gradeCalls)
	}

	// 2. Sports caches ONLY --resources, never appointments or live slots
	sportsCalls := installCountingBrowserHook(t, func(_ int, input object) string {
		switch input["scope"] {
		case "resources":
			return `{"state":"ok","scope":"resources","service":"体育场馆预约","count":1,"empty":false,"resources":[{"id":"RES1","name":"九龙湖羽毛球馆","type":"羽毛球场","capacity":"4","available_number":2}]}`
		case "slots":
			return `{"state":"ok","scope":"resource_slots","service":"体育场馆预约","resource":"九龙湖羽毛球馆","resource_query":"九龙湖羽毛球馆","date":"2026-12-08","count":1,"empty":false,"slots":[{"start":"08:00","end":"09:00","can_appointment_number":2}]}`
		default:
			return `{"state":"ok","scope":"my_appointments","service":"体育场馆预约","limit":10,"offset":0,"total_count":0,"count":0,"empty":true,"appointments":[]}`
		}
	})
	_ = readResult(t, 0, "sports", "--resources")
	_ = readResult(t, 0, "sports", "--resources")
	if *sportsCalls != 1 {
		t.Fatalf("expected sports --resources cache hit, got %d calls", *sportsCalls)
	}
	_ = readResult(t, 0, "sports")
	_ = readResult(t, 0, "sports")
	if *sportsCalls != 3 {
		t.Fatalf("expected sports appointments NOT to cache, got %d calls", *sportsCalls)
	}
	_ = readResult(t, 0, "sports", "--resource", "九龙湖羽毛球馆", "--date", "2026-12-08")
	_ = readResult(t, 0, "sports", "--resource", "九龙湖羽毛球馆", "--date", "2026-12-08")
	if *sportsCalls != 5 {
		t.Fatalf("expected sports slots NOT to cache, got %d calls", *sportsCalls)
	}

	// 3. Campus calendar caches for 7 days and supports --refresh
	httpHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits++
		_, _ = w.Write([]byte(`<html><head><title>东南大学2026-2027学年校历</title></head><body><a href="/_upload/article/files/2026-2027校历.pdf">东南大学2026-2027学年校历.pdf</a></body></html>`))
	}))
	defer srv.Close()
	prevOrigin := campusCalendarBaseURL
	campusCalendarBaseURL = srv.URL
	t.Cleanup(func() { campusCalendarBaseURL = prevOrigin })

	_ = readResult(t, 0, "campus", "calendar")
	_ = readResult(t, 0, "campus", "calendar")
	if httpHits != 1 {
		t.Fatalf("expected campus calendar cache hit (1 HTTP request), got %d", httpHits)
	}
	_ = readResult(t, 0, "campus", "calendar", "--refresh")
	if httpHits != 2 {
		t.Fatalf("expected campus calendar --refresh to re-fetch (2 HTTP requests), got %d", httpHits)
	}
}

func TestDefaultTestIsolationGuardBypassesCacheWithoutEnv(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	t.Setenv("SEU_CLI_CACHE_DIR", "")

	calls := installCountingBrowserHook(t, func(call int, _ object) string {
		score := "90"
		if call == 2 {
			score = "95"
		}
		return `{"state":"ok","level":"undergrad","term":"2026-2027-1","courses":[{"term":"2026-2027-1","course_name":"高等数学","course_code":"MATH101","credits":4,"score":` + score + `,"grade_level":"A","course_nature":"必修","course_category":"学科基础","study_mode":"初修","passed":true}]}`
	})

	r1 := readResult(t, 0, "grades", "--level", "undergrad")
	r2 := readResult(t, 0, "grades", "--level", "undergrad")
	if *calls != 2 {
		t.Fatalf("expected callBrowserHook != nil without SEU_CLI_CACHE_DIR to bypass cache, got %d calls", *calls)
	}
	if r1["courses"].([]any)[0].(map[string]any)["score"] != float64(90) ||
		r2["courses"].([]any)[0].(map[string]any)["score"] != float64(95) {
		t.Fatalf("unexpected cached bleed across mocked runs: r1=%v r2=%v", r1, r2)
	}
	if _, err := os.Stat(filepath.Join(fakeHome, ".seu-cli", "cache")); !os.IsNotExist(err) {
		t.Fatalf("expected no cache dir written under HOME when callBrowserHook is active, stat err=%v", err)
	}
}

func TestChromeRunnerIdleReaperExitsWhenBrowserUnreachable(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	profile := t.TempDir()
	pidFile := filepath.Join(profile, "reaper.pid")
	cmd := exec.Command(node, "--input-type=module", "-e", chromeRunner, "--", "--idle-reaper", "--profile="+profile)
	cmd.Env = append(os.Environ(), "SEU_CLI_IDLE_POLL_MS=30", "SEU_CLI_IDLE_TIMEOUT_MS=50")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("idle reaper failed: %v (output=%s)", err, out)
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Fatalf("expected reaper.pid to be cleaned up on exit, err=%v", err)
	}
}

func TestChromeRunnerIdleReaperClosesIdleBrowserOverWebSocket(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	profile := t.TempDir()
	harness := `
import crypto from 'node:crypto';
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { spawn } from 'node:child_process';

const profile = process.env.TEST_REAPER_PROFILE;
const runnerSrc = process.env.TEST_RUNNER_SRC;
let browserClosed = false;

const server = http.createServer((req, res) => {
  if (req.url === '/json/version') {
    const addr = server.address();
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ webSocketDebuggerUrl: 'ws://127.0.0.1:' + addr.port + '/devtools/browser/mock' }));
    return;
  }
  res.writeHead(404);
  res.end();
});

server.on('upgrade', (req, socket) => {
  const key = req.headers['sec-websocket-key'];
  const accept = crypto.createHash('sha1').update(key + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
  socket.write(
    'HTTP/1.1 101 Switching Protocols\r\n' +
    'Upgrade: websocket\r\n' +
    'Connection: Upgrade\r\n' +
    'Sec-WebSocket-Accept: ' + accept + '\r\n\r\n'
  );
  socket.on('data', buf => {
    if (buf.length < 6 || (buf[0] & 0x0f) !== 1) return;
    const masked = (buf[1] & 0x80) !== 0;
    let len = buf[1] & 0x7f;
    let offset = 2;
    if (len === 126) { len = buf.readUInt16BE(2); offset = 4; }
    const mask = masked ? buf.subarray(offset, offset + 4) : null;
    if (masked) offset += 4;
    const payload = Buffer.alloc(len);
    for (let i = 0; i < len; i++) {
      payload[i] = masked ? (buf[offset + i] ^ mask[i % 4]) : buf[offset + i];
    }
    const msg = JSON.parse(payload.toString('utf8'));
    if (msg.method === 'Browser.close') {
      browserClosed = true;
      const reply = Buffer.from(JSON.stringify({ id: msg.id, result: {} }), 'utf8');
      const frame = Buffer.alloc(2 + reply.length);
      frame[0] = 0x81;
      frame[1] = reply.length;
      reply.copy(frame, 2);
      socket.write(frame);
      socket.end();
    }
  });
});

await new Promise(r => server.listen(0, '127.0.0.1', r));
const port = server.address().port;
fs.writeFileSync(path.join(profile, 'devtools-port.json'), JSON.stringify({ port }));
fs.writeFileSync(path.join(profile, 'last-used.txt'), String(Date.now() - 20 * 60 * 1000));

const child = spawn(process.execPath, ['--input-type=module', '-e', runnerSrc, '--', '--idle-reaper', '--profile=' + profile], {
  env: { ...process.env, SEU_CLI_IDLE_POLL_MS: '30', SEU_CLI_IDLE_TIMEOUT_MS: '1000' },
  stdio: 'inherit',
});
const exitCode = await new Promise(r => child.on('exit', r));
server.close();
if (exitCode !== 0 || !browserClosed) {
  process.exit(1);
}
if (fs.existsSync(path.join(profile, 'devtools-port.json')) || fs.existsSync(path.join(profile, 'reaper.pid'))) {
  process.exit(2);
}
`
	cmd := exec.Command(node, "--input-type=module", "-e", harness)
	cmd.Env = append(os.Environ(), "TEST_REAPER_PROFILE="+profile, "TEST_RUNNER_SRC="+chromeRunner)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("idle reaper ws close test failed: %v (output=%s)", err, out)
	}
}

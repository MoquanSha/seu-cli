package cli

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Synthetic stand-ins for the page APIs the embedded script touches.
const campusInfoFixture = `
const emitted = [];
const emit = value => emitted.push(value);
const input = { year: null, space: null };
const opened = [];
async function open(_page, url) { opened.push(url); }
async function atLogin() { return false; }
let lookupReply = null;
async function lookupTask() { return lookupReply; }
let location = {
  origin: "https://jwc.seu.edu.cn", pathname: "/xl/list.htm", href: "https://jwc.seu.edu.cn/xl/list.htm",
};
let document = null;

const link = (title, href) => ({
  getAttribute: name => (name === "title" ? title : name === "href" ? href : null),
});
const makeDocument = (title, links) => ({
  title,
  querySelectorAll: selector => (selector === "a[title][href]" ? links : []),
  querySelector: () => null,
});
`

// campusInfoScript runs the embedded script against a synthetic page and
// decodes the JSON line the scenario prints.
func campusInfoScript(t *testing.T, scenario string) object {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed to run the embedded browser script")
	}
	cmd := exec.Command(node, "--input-type=module")
	cmd.Stdin = strings.NewReader(campusInfoFixture + readCampusInfo + "\n" + scenario)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("browser script: %v\n%s", err, output)
	}
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

func TestCampusCalendarIndexView(t *testing.T) {
	reply := campusInfoScript(t, `
document = makeDocument("东南大学2026-2027学年校历", [
  link("东南大学2026-2027学年校历", "/xl/2026.htm"),
  link("东南大学2026-2027学年校历", "/xl/2026.htm"),
  link("东南大学2025-2026学年校历", "https://jwc.seu.edu.cn/xl/2025.htm#top"),
  link("东南大学2024-2025学年校历", "http://jwc.seu.edu.cn/xl/2024.htm"),
  link("东南大学2023-2024学年校历", "https://evil.example.com/xl/2023.htm"),
  link("", "/xl/2022.htm"),
  link("2022-2023学年校历", "/xl/2022.htm"),
  link("东南大学2021-2022学年校历（修订）", "/xl/2021.htm"),
]);
console.log(JSON.stringify(calendarIndexView()));
`)
	if reply["title"] != "东南大学2026-2027学年校历" ||
		reply["url"] != "https://jwc.seu.edu.cn/xl/list.htm" {
		t.Fatal(reply)
	}
	years := reply["years"].([]any)
	if len(years) != 2 {
		t.Fatalf("expected two deduplicated same-origin years: %v", years)
	}
	first := object(years[0].(map[string]any))
	second := object(years[1].(map[string]any))
	if first["year"] != "2026-2027" || first["title"] != "东南大学2026-2027学年校历" ||
		first["url"] != "https://jwc.seu.edu.cn/xl/2026.htm" {
		t.Fatal(first)
	}
	// The real href is resolved, not derived, and the fragment is dropped.
	if second["year"] != "2025-2026" || second["url"] != "https://jwc.seu.edu.cn/xl/2025.htm" {
		t.Fatal(second)
	}
}

// Only the index evidence page counts, and a foreign page is refused without
// echoing its address back.
func TestCampusCalendarIndexRejectsForeignPages(t *testing.T) {
	for _, test := range []struct {
		name     string
		location string
		state    string
	}{
		{"other origin", `{ origin: "http://jwc.seu.edu.cn", pathname: "/xl/list.htm", href: "http://jwc.seu.edu.cn/xl/list.htm" }`, "origin_unverified"},
		{"other host", `{ origin: "https://evil.example.com", pathname: "/xl/list.htm", href: "https://evil.example.com/xl/list.htm" }`, "origin_unverified"},
		{"other path", `{ origin: "https://jwc.seu.edu.cn", pathname: "/xl/2026.htm", href: "https://jwc.seu.edu.cn/xl/2026.htm" }`, "path_unverified"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := campusInfoScript(t, `
location = `+test.location+`;
document = makeDocument("东南大学2026-2027学年校历", [link("东南大学2026-2027学年校历", "/xl/2026.htm")]);
console.log(JSON.stringify(calendarIndexView()));
`)
			if reply["state"] != test.state || reply["years"] != nil {
				t.Fatalf("a page outside the index evidence was accepted: %v", reply)
			}
			if _, present := reply["url"]; present {
				t.Fatalf("a refused page must not be echoed: %v", reply)
			}
		})
	}
}

func TestCampusCalendarPageView(t *testing.T) {
	reply := campusInfoScript(t, `
location = { origin: "https://jwc.seu.edu.cn", pathname: "/xl/2026.htm", href: "https://jwc.seu.edu.cn/xl/2026.htm" };
document = makeDocument("东南大学2026-2027学年校历", [
  link("2026-2027学年校历", "/_upload/article/files/2026.jpg"),
  link("2026-2027学年校历", "/_upload/article/files/2026.jpg"),
  link("节假日安排", "/_upload/article/files/holiday.pdf"),
  link("上课时间", "/_upload/article/files/time.PNG"),
  link("无扩展名校历", "/_upload/article/files/readme"),
  link("无关通知附件", "/_upload/article/files/notice.pdf"),
  link("外部校历图片", "https://evil.example.com/_upload/a.jpg"),
  link("校历正文链接", "/xl/other.htm"),
]);
console.log(JSON.stringify(calendarPageView()));
`)
	attachments := reply["attachments"].([]any)
	if len(attachments) != 3 {
		t.Fatalf("expected three relevant named upload attachments: %v", attachments)
	}
	want := []object{
		{"name": "2026-2027学年校历", "url": "https://jwc.seu.edu.cn/_upload/article/files/2026.jpg", "kind": "校历"},
		{"name": "节假日安排", "url": "https://jwc.seu.edu.cn/_upload/article/files/holiday.pdf", "kind": "节假日"},
		{"name": "上课时间", "url": "https://jwc.seu.edu.cn/_upload/article/files/time.PNG", "kind": "上课时间"},
	}
	for index, expected := range want {
		got := object(attachments[index].(map[string]any))
		for key, value := range expected {
			if got[key] != value {
				t.Fatalf("attachment %d: %v, want %v", index, got, expected)
			}
		}
	}
}

func TestCampusCalendarPageRejectsForeignOrigin(t *testing.T) {
	reply := campusInfoScript(t, `
location = { origin: "https://evil.example.com", pathname: "/xl/2026.htm", href: "https://evil.example.com/xl/2026.htm" };
document = makeDocument("东南大学2026-2027学年校历", [link("校历", "/_upload/a.jpg")]);
console.log(JSON.stringify(calendarPageView()));
`)
	if reply["state"] != "origin_unverified" || reply["attachments"] != nil {
		t.Fatalf("a foreign page was accepted: %v", reply)
	}
	if _, present := reply["url"]; present {
		t.Fatalf("a refused page must not be echoed: %v", reply)
	}
}

func TestCampusCalendarFlow(t *testing.T) {
	const probe = `
const page = {
  async evaluate(fn) {
    if (fn === calendarIndexView) return INDEX;
    if (fn === calendarPageView) return VIEW;
    return null;
  },
};
const result = await readCalendar(page, YEAR);
console.log(JSON.stringify({ ...result, opened }));
`
	const index = `{ title: "东南大学2026-2027学年校历", url: "https://jwc.seu.edu.cn/xl/list.htm",
  years: [{ year: "2025-2026", title: "东南大学2025-2026学年校历", url: "https://jwc.seu.edu.cn/xl/2025.htm" }] }`
	const view = `{ title: "TITLE", url: "https://jwc.seu.edu.cn/xl/2025.htm", attachments: ATTACHMENTS }`
	const one = `[{ name: "校历", url: "https://jwc.seu.edu.cn/_upload/a.jpg", kind: "校历" }]`
	for _, test := range []struct {
		name        string
		year        string
		index       string
		title       string
		attachments string
		state       string
		opened      int
	}{
		{"current page", "null", index, "东南大学2026-2027学年校历", one, "ok", 1},
		{"requested year", `"2025-2026"`, index, "东南大学2025-2026学年校历", one, "ok", 2},
		{"unknown year", `"2024-2025"`, index, "东南大学2025-2026学年校历", one, "year_not_found", 1},
		{"title disagrees", `"2025-2026"`, index, "东南大学2024-2025学年校历", one, "title_unverified", 2},
		{"title without a year", `"2025-2026"`, index, "校历", one, "title_unverified", 2},
		{"no readable attachments", `"2025-2026"`, index, "东南大学2025-2026学年校历", "[]", "attachments_missing", 2},
		{"foreign index", "null", `{ state: "origin_unverified" }`, "东南大学2025-2026学年校历", one, "origin_unverified", 1},
		{"index path unverified", "null", `{ state: "path_unverified" }`, "东南大学2025-2026学年校历", one, "path_unverified", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			shaped := strings.ReplaceAll(view, "TITLE", test.title)
			shaped = strings.ReplaceAll(shaped, "ATTACHMENTS", test.attachments)
			scenario := strings.ReplaceAll(probe, "INDEX", test.index)
			scenario = strings.ReplaceAll(scenario, "VIEW", shaped)
			scenario = strings.ReplaceAll(scenario, "YEAR", test.year)
			reply := campusInfoScript(t, scenario)
			if reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
			opened, _ := reply["opened"].([]any)
			if len(opened) != test.opened || opened[0] != "https://jwc.seu.edu.cn/xl/list.htm" {
				t.Fatalf("unexpected navigation: %v", opened)
			}
			switch test.state {
			case "year_not_found":
				available, _ := reply["available"].([]any)
				if len(available) != 1 || available[0] != "2025-2026" {
					t.Fatalf("expected the listed years: %v", reply)
				}
			case "origin_unverified", "path_unverified":
				if _, present := reply["url"]; present {
					t.Fatalf("a refused page must not be echoed: %v", reply)
				}
			case "attachments_missing":
				if reply["year"] != "2025-2026" || reply["source"] != "https://jwc.seu.edu.cn/xl/2025.htm" ||
					len(reply["attachments"].([]any)) != 0 {
					t.Fatalf("the missing-attachment state must still carry what was verified: %v", reply)
				}
			case "ok":
				if reply["source"] != "https://jwc.seu.edu.cn/xl/2025.htm" ||
					len(reply["attachments"].([]any)) != 1 {
					t.Fatal(reply)
				}
			}
		})
	}
}

// An existing same-named space must never be reported as newly created, so the
// Go side leaves it alone instead of finishing it.
func TestCampusCalendarRunReportsNewSpace(t *testing.T) {
	const probe = `
lookupReply = {
  task: {
    spaceId: 5,
    async pages() { return [page]; },
  },
  newSpace: NEW,
};
const page = {
  async evaluate(fn) {
    if (fn === calendarIndexView) {
      return { title: "东南大学2026-2027学年校历", url: "https://jwc.seu.edu.cn/xl/list.htm", years: [] };
    }
    if (fn === calendarPageView) {
      return { title: "东南大学2026-2027学年校历", url: "https://jwc.seu.edu.cn/xl/list.htm",
        attachments: [{ name: "校历", url: "https://jwc.seu.edu.cn/_upload/a.jpg", kind: "校历" }] };
    }
    return null;
  },
};
await run();
console.log(JSON.stringify(emitted.at(-1)));
`
	for _, test := range []struct {
		name string
		new  string
		want any
	}{
		{"reused space", "false", false},
		{"fresh space", "true", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := campusInfoScript(t, strings.ReplaceAll(probe, "NEW", test.new))
			if reply["state"] != "ok" || reply["new_space"] != test.want || reply["space"] != float64(5) {
				t.Fatalf("want new_space %v, got %v", test.want, reply)
			}
		})
	}
}

func stubCampusBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installStub(t, bin, "ego-browser", stubSpec{
		Kind:       "browser",
		RecordFile: calls,
		Append:     true,
		Rules: []stubRule{
			{ContainsLine: `"space"`, Reply: `{"state":"finished"}`},
		},
		Default: stubRule{Reply: reply},
	})
	t.Setenv("PATH", bin)
	return calls
}

const campusCalendarReply = `{"state":"ok","title":"东南大学2026-2027学年校历","year":"2026-2027",` +
	`"source":"https://jwc.seu.edu.cn/xl/list.htm",` +
	`"attachments":[{"name":"校历","url":"https://jwc.seu.edu.cn/_upload/a.jpg","kind":"校历"}],` +
	`"space":8,"new_space":true}`

func TestCampusCalendarInput(t *testing.T) {
	for _, test := range []struct {
		name  string
		flags []string
		input string
	}{
		{"default", nil, `{"year":""}`},
		{"year", []string{"--year", "2026-2027"}, `{"year":"2026-2027"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubCampusBrowser(t, campusCalendarReply)
			reply := readResult(t, 0, append([]string{"campus", "calendar"}, test.flags...)...)
			if reply["state"] != "ok" || reply["year"] != "2026-2027" || reply["space"] != nil {
				t.Fatalf("a freshly created space must be cleaned up: %v", reply)
			}
			got, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if want := "const input = " + test.input + ";\n"; !strings.HasPrefix(string(got), want) {
				t.Fatalf("browser input = %q, want prefix %q", got, want)
			}
		})
	}
}

// A reused space must survive: no finish call, and the space stays in the reply.
func TestCampusCalendarKeepsReusedSpace(t *testing.T) {
	calls := stubCampusBrowser(t, strings.ReplaceAll(campusCalendarReply, `"new_space":true`, `"new_space":false`))
	reply := readResult(t, 0, "campus", "calendar")
	if reply["state"] != "ok" || reply["space"] != float64(8) {
		t.Fatalf("a reused space must be left alone: %v", reply)
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), `{"space":8}`) {
		t.Fatalf("a reused space must not be finished: %q", got)
	}
}

func TestCampusCalendarYearValidation(t *testing.T) {
	for _, year := range []string{"2026", "2026-2028", "2026-2026", "abcd-efgh", "2026/2027", " 2026-2027"} {
		t.Run(year, func(t *testing.T) {
			calls := stubCampusBrowser(t, campusCalendarReply)
			code, output, stderr := invoke("campus", "calendar", "--year", year)
			if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("expected no browser call, stat %q returned %v", calls, err)
			}
			if code != 2 || output != "" || !strings.Contains(stderr, "--year") {
				t.Fatalf("expected a usage error, got status %d, stdout %q, stderr %q", code, output, stderr)
			}
		})
	}
}

func TestCampusCalendarFailureStates(t *testing.T) {
	for _, test := range []struct {
		name   string
		reply  string
		status int
		state  string
	}{
		{"origin unverified", `{"state":"origin_unverified","space":8,"new_space":true}`, 1, "origin_unverified"},
		{"path unverified", `{"state":"path_unverified","space":8,"new_space":true}`, 1, "path_unverified"},
		{"year not found", `{"state":"year_not_found","year":"2024-2025","available":[],"space":8,"new_space":true}`, 1, "year_not_found"},
		{"title unverified", `{"state":"title_unverified","title":"校历","space":8,"new_space":true}`, 1, "title_unverified"},
		{"attachments missing", `{"state":"attachments_missing","title":"东南大学2026-2027学年校历","year":"2026-2027","source":"https://jwc.seu.edu.cn/xl/list.htm","attachments":[],"space":8,"new_space":true}`, 1, "attachments_missing"},
		{"page unverified", `{"state":"page_unverified","space":8,"new_space":true}`, 1, "page_unverified"},
		{"space missing", `{"state":"calendar_space_missing","space":9}`, 1, "calendar_space_missing"},
		{"browser error", `{"state":"browser_error","space":8,"new_space":true}`, 1, "browser_error"},
		{"missing source", `{"state":"ok","title":"东南大学2026-2027学年校历","year":"2026-2027","attachments":[{"name":"校历"}],"space":8,"new_space":true}`, 1, "error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubCampusBrowser(t, test.reply)
			if reply := readResult(t, test.status, "campus", "calendar"); reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
		})
	}
}

// A raw "[]" is not an empty value by length, so the reply check must judge the
// JSON value: no relevant attachment may not pass, a named calendar PDF must.
func TestCampusCalendarAttachments(t *testing.T) {
	const head = `{"state":"ok","title":"东南大学2025-2026学年校历","year":"2025-2026",` +
		`"source":"https://jwc.seu.edu.cn/xl/2025.htm","attachments":`
	for _, test := range []struct {
		name        string
		attachments string
		status      int
		state       string
	}{
		{"no relevant attachments", `[]`, 1, "error"},
		{"valid calendar pdf", `[{"name":"2025-2026学年校历","url":"https://jwc.seu.edu.cn/_upload/article/files/2025.pdf","kind":"校历"}]`, 0, "ok"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubCampusBrowser(t, head+test.attachments+`,"space":8,"new_space":true}`)
			reply := readResult(t, test.status, "campus", "calendar")
			if reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
			if test.state != "ok" {
				return
			}
			if reply["year"] != "2025-2026" {
				t.Fatalf("the measured academic year must be kept: %v", reply)
			}
			attachments := reply["attachments"].([]any)
			first := object(attachments[0].(map[string]any))
			if len(attachments) != 1 || first["kind"] != "校历" ||
				first["url"] != "https://jwc.seu.edu.cn/_upload/article/files/2025.pdf" {
				t.Fatalf("the calendar PDF must be reported as read: %v", reply)
			}
		})
	}
}

func TestCampusShuttle(t *testing.T) {
	reply := readResult(t, 0, "campus", "shuttle")
	if reply["state"] != "ok" {
		t.Fatal(reply)
	}
	entry := object(reply["live_entry"].(map[string]any))
	if entry["kind"] != "live" || !strings.Contains(entry["name"].(string), "接驳车") {
		t.Fatal(entry)
	}
	sources := reply["public_sources"].([]any)
	if len(sources) != 2 {
		t.Fatalf("expected two public sources: %v", sources)
	}
	want := []string{"https://yingxin.seu.edu.cn/27756/list.htm", "https://zwc.seu.edu.cn/_s77/60882/listm.psp"}
	for index, url := range want {
		source := object(sources[index].(map[string]any))
		if source["kind"] != "notice" || source["url"] != url {
			t.Fatalf("source %d: %v", index, source)
		}
	}
	// The command only hands out entry points: no timetable, no arrival estimate.
	for _, forbidden := range []string{"timetable", "schedule", "arrival", "eta", "records"} {
		if _, present := reply[forbidden]; present {
			t.Fatalf("shuttle must not report %q: %v", forbidden, reply)
		}
	}
}

func TestCampusSchema(t *testing.T) {
	group := readResult(t, 0, "schema", "campus")
	wantAuth := map[string]string{
		"calendar": "none",
		"chargers": "none",
		"dorm":     "none",
		"guide":    "none",
		"map":      "none",
		"messages": "local_client",
		"schedule": "local_client",
		"shuttle":  "none",
	}
	seen := map[string]bool{}
	for _, entry := range group["commands"].([]any) {
		spec := object(entry.(map[string]any))
		path := spec["command"].([]any)
		if len(path) != 2 || path[0] != "campus" || spec["effect"] != "read" {
			t.Fatalf("unexpected schema entry: %v", spec)
		}
		name := path[1].(string)
		expectedAuth, ok := wantAuth[name]
		if !ok || spec["authentication"] != expectedAuth {
			t.Fatalf("unexpected schema entry: %v", spec)
		}
		seen[name] = true
	}
	if len(seen) != len(wantAuth) {
		t.Fatalf("unexpected commands: %v", seen)
	}
	calendar := readResult(t, 0, "schema", "campus", "calendar")
	flags := map[string]object{}
	for _, parameter := range calendar["parameters"].([]any) {
		flag := object(parameter.(map[string]any))
		flags[flag["name"].(string)] = flag
	}
	if len(flags) != 1 || flags["year"]["type"] != "string" ||
		flags["year"]["default"] != "" || flags["year"]["required"] != false {
		t.Fatalf("unexpected calendar flags: %v", flags)
	}
	code, output, stderr := invoke("campus")
	if code != 2 || output != "" || !strings.Contains(stderr, "子命令") {
		t.Fatalf("bare group: status %d, stdout %q, stderr %q", code, output, stderr)
	}
}

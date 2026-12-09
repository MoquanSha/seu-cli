package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSpendingDateUsage(t *testing.T) {
	input := stubSpendingBrowser(t)
	for _, test := range []struct {
		name, diagnostic string
		flags            []string
	}{
		{"missing to", "to", []string{"--from=2024-02-29"}},
		{"missing from", "from", []string{"--to=2024-03-01"}},
		{"empty to", "--to", []string{"--from=2024-02-29", "--to="}},
		{"invalid calendar date", "--from", []string{"--from=2023-02-29", "--to=2024-03-01"}},
		{"noncanonical date", "--to", []string{"--from=2024-02-29", "--to=2024-03-1"}},
		{"reversed", "早于或等于", []string{"--from=2024-03-01", "--to=2024-02-29"}},
		{"explicit default days", "days", []string{"--days=7", "--from=2024-02-29", "--to=2024-03-01"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, output, diagnostic := invoke(append([]string{"spending"}, test.flags...)...)
			if code != 2 || output != "" || !strings.Contains(diagnostic, test.diagnostic) {
				t.Fatalf("status %d, stdout %q, stderr %q", code, output, diagnostic)
			}
		})
	}
	if reply := readResult(t, 1, "spending", "--days=0"); reply["state"] != "error" {
		t.Fatal(reply)
	}
	if _, err := os.Stat(input); !os.IsNotExist(err) {
		t.Fatalf("browser input was created or could not be checked: %v", err)
	}
}

func TestSpendingPeriods(t *testing.T) {
	input := stubSpendingBrowser(t)
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, start, end string
		flags            []string
		days             int
	}{
		{name: "default seven days", days: 7},
		{name: "explicit days", flags: []string{"--days=2"}, days: 2},
		{name: "date range", flags: []string{"--from", "2024-02-29", "--to", "2024-03-01"}, start: "2024-02-29", end: "2024-03-01"},
		{name: "single day", flags: []string{"--from=2024-02-29", "--to=2024-02-29"}, start: "2024-02-29", end: "2024-02-29"},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := time.Now().In(shanghai).Format(time.DateOnly)
			reply := readResult(t, 0, append([]string{"spending"}, test.flags...)...)
			after := time.Now().In(shanghai).Format(time.DateOnly)
			wire, err := os.ReadFile(input)
			if err != nil {
				t.Fatal(err)
			}
			var dates struct{ Start, End, Today, Yesterday string }
			encoded := strings.TrimSuffix(strings.TrimPrefix(string(wire), "const input = "), ";\n")
			if err := json.Unmarshal([]byte(encoded), &dates); err != nil {
				t.Fatal(err)
			}
			today, err := time.Parse(time.DateOnly, dates.Today)
			if err != nil || (dates.Today != before && dates.Today != after) || dates.Yesterday != today.AddDate(0, 0, -1).Format(time.DateOnly) {
				t.Fatalf("incorrect Shanghai date labels: %+v", dates)
			}
			start, end := test.start, test.end
			if test.days > 0 {
				start, end = today.AddDate(0, 0, 1-test.days).Format(time.DateOnly), dates.Today
			}
			period := reply["period"].(map[string]any)
			if dates.Start != start || dates.End != end || period["start"] != start || period["end"] != end || period["timezone"] != "Asia/Shanghai" {
				t.Fatalf("want %s to %s in Shanghai, browser input %+v, JSON period %v", start, end, dates, period)
			}
		})
	}
}

func TestSpendingPaginationDateRange(t *testing.T) {
	const fixture = `
const input = {
  start: "2024-02-29", end: "2024-03-01", today: "2024-03-04", yesterday: "2024-03-03",
};
const pages = [
  [["测试今日", "-99.00", "", "今天 08:00:00"], ["测试昨日", "-99.00", "", "昨天 08:00:00"]],
  [["测试区间外", "-99.00", "", "2024-03-02 00:00:00"], ["测试止日", "-1.25", "", "2024-03-01 23:59:59"]],
  [["测试止日", "-2.25", "", "2024-03-01 00:00:00"], ["测试起日", "-3.50", "", "2024-02-29 00:00:00"]],
  [["测试退款", "+3.00", "", "2024-02-29 00:00:00"], ["测试区间外", "-99.00", "", "2024-02-28 23:59:59"]],
];
let pageIndex = -1;
const page = {
  async click() { pageIndex += 1; },
  async waitForFunction() {},
  async evaluate(_view, { pageNumber }) {
    if (pageNumber === 0) return {};
    if (pageNumber !== pageIndex + 1 || !pages[pageIndex]) throw new Error("Unexpected page");
    return { load: {}, total: 8, next: pageIndex + 1 < pages.length, rows: pages[pageIndex] };
  },
};
async function lookupTask() { return null; }
`
	output := runNodeScript(t, fixture+readSpending+"\nconsole.log(JSON.stringify(await readBilling(page)));\n", nil)
	var reply struct {
		State   string
		Records []transaction
	}
	if err := json.Unmarshal(output, &reply); err != nil || reply.State != "ok" {
		t.Fatalf("browser script returned %q: %v", output, err)
	}
	var timestamps []string
	for _, row := range reply.Records {
		timestamps = append(timestamps, row.Date+" "+row.Time)
	}
	want := []string{"2024-03-01 23:59:59", "2024-03-01 00:00:00", "2024-02-29 00:00:00", "2024-02-29 00:00:00"}
	if !slices.Equal(timestamps, want) {
		t.Fatalf("got %v, want %v", timestamps, want)
	}
	report, err := summarizeSpending(reply.Records)
	if err != nil {
		t.Fatal(err)
	}
	if summary := report["summary"].(object); summary["spent"] != "7.00" || summary["income"] != "3.00" {
		t.Fatal(summary)
	}
}

func stubSpendingBrowser(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	input := filepath.Join(bin, "input")
	installBrowserHook(t, stubSpec{
		Kind:       "browser",
		RecordFile: input,
		Default:    stubRule{Reply: `{"state":"ok","records":[]}`},
	})
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return input
}

func spendingScript(t *testing.T, fixture string) browserReply {
	t.Helper()
	output := runNodeScript(t, fixture+readSpending+"\nconsole.log(JSON.stringify(await readBilling(page)));\n", nil)
	var reply browserReply
	if err := json.Unmarshal(output, &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

// 流水不按入账时间倒序时不再整体失败：一条早于起日的记录不能让读取提前收工，
// 要读到整页都早于起日为止，再统一排序并标出 reordered。
func TestSpendingToleratesUnorderedPages(t *testing.T) {
	reply := spendingScript(t, `
const input = { start: "2024-03-01", end: "2024-03-04", today: "2024-03-04", yesterday: "2024-03-03" };
const pages = [
  [["测试乙", "-2.00", "", "2024-03-02 09:00:00"], ["测试甲", "-1.00", "", "今天 08:00:00"]],
  [["测试区间外", "-99.00", "", "2024-02-20 10:00:00"], ["测试丙", "-3.00", "", "昨天 12:00:00"]],
  [["测试丁", "-4.00", "", "2024-03-01 07:00:00"], ["测试区间外", "-99.00", "", "2024-02-28 10:00:00"]],
  [["测试区间外", "-99.00", "", "2024-02-27 10:00:00"], ["测试区间外", "-99.00", "", "2024-02-26 10:00:00"]],
  [["不该读到", "-99.00", "", "2024-03-01 00:00:00"], ["不该读到", "-99.00", "", "2024-02-25 10:00:00"]],
];
let pageIndex = -1;
const page = {
  async click() { pageIndex += 1; },
  async waitForFunction() {},
  async evaluate(_view, { pageNumber }) {
    if (pageNumber === 0) return {};
    if (pageNumber !== pageIndex + 1 || !pages[pageIndex]) throw new Error("Unexpected page");
    return { load: {}, total: 10, next: pageIndex + 1 < pages.length, rows: pages[pageIndex] };
  },
};
async function lookupTask() { return null; }
`)
	if reply.state() != "ok" || string(reply["reordered"]) != "true" {
		t.Fatal(reply)
	}
	var rows []transaction
	if err := json.Unmarshal(reply["records"], &rows); err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, row := range rows {
		seen = append(seen, row.Date+" "+row.Time+" "+row.Description)
	}
	want := []string{
		"2024-03-04 08:00:00 测试甲", "2024-03-03 12:00:00 测试丙",
		"2024-03-02 09:00:00 测试乙", "2024-03-01 07:00:00 测试丁",
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("got %v, want %v", seen, want)
	}
}

func TestSpendingIgnoresHeaderGutter(t *testing.T) {
	reply := spendingScript(t, `
const input = {
  card_origin: "https://card.example", start: "2024-03-04", end: "2024-03-04", today: "2024-03-04",
};
const location = { origin: input.card_origin, pathname: "/campus-card-pc/billing" };
const text = innerText => ({ innerText });
let loaded = false;
const performance = { timeOrigin: 1, getEntriesByType: () => loaded
  ? [{ name: input.card_origin + "/billing", initiatorType: "fetch", responseStatus: 200 }] : [] };
const headers = ["内容", "金额", "支付方式", "入账时间"].map(text);
const cells = ["测试餐费", "-1.00", "校园卡", "今天 08:00:00"].map(text);
const table = {
  querySelectorAll(selector) {
    if (selector === ".el-table__header-wrapper th:not(.gutter)") return headers;
    if (selector === ".el-table__header-wrapper th") return [...headers, text("")];
    return [{ cells }];
  },
};
const nodes = {
  ".el-table": table, ".el-pagination__total": text("共 1 条"),
  ".el-pager .active": text("1"), ".el-pagination .btn-next": { disabled: true },
};
const document = { querySelector: selector => nodes[selector] ?? null, querySelectorAll: () => [] };
const page = {
  async click() { loaded = true; },
  async waitForFunction() {},
  async evaluate(fn, arg) { return fn(arg); },
};
async function lookupTask() { return null; }
`)
	if reply.state() != "ok" {
		t.Fatal(reply)
	}
	var rows []transaction
	if err := json.Unmarshal(reply["records"], &rows); err != nil || len(rows) != 1 || rows[0].Amount != "-1.00" {
		t.Fatalf("records %s, decode error %v", reply["records"], err)
	}
}

// 账单页读不出来时要说明卡在第几页的哪一环，而不是只有一个笼统状态。
func TestSpendingExplainsWhyBillingIsUnavailable(t *testing.T) {
	for _, test := range []struct {
		name, dom, reason string
	}{
		{"wrong path", `location.pathname = "/campus-card-pc/home";`, "path_not_billing"},
		{"no table", ``, "table_missing"},
		{"total unparsed", `nodes[".el-table"] = table(); nodes[".el-pagination__total"] = text("共 1,024 条");`, "pagination_total_unparsed"},
		{"headers changed", `
nodes[".el-table"] = table({ headers: ["内容", "金额", "渠道", "入账时间"], rows: [["a", "-1.00", "", "今天 08:00:00"]] });
nodes[".el-pagination__total"] = text("共 1 条"); nodes[".el-pager .active"] = text("1");
nodes[".el-pagination .btn-next"] = { disabled: true };`, "columns_unrecognized"},
		{"nothing wrong on the page", `
nodes[".el-table"] = table({ headers: ["内容", "金额", "支付方式", "入账时间"], rows: [["a", "-1.00", "", "今天 08:00:00"]] });
nodes[".el-pagination__total"] = text("共 1 条"); nodes[".el-pager .active"] = text("1");
nodes[".el-pagination .btn-next"] = { disabled: true };`, "response_not_observed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := spendingScript(t, `
const input = { card_origin: "https://card.example", start: "2024-03-01", end: "2024-03-04", today: "2024-03-04", yesterday: "2024-03-03" };
const location = { origin: "https://card.example", pathname: "/campus-card-pc/billing" };
const text = value => ({ innerText: value });
const table = ({ headers = [], rows = [] } = {}) => ({
  querySelectorAll: selector => selector.includes("th") ? headers.map(text)
    : rows.map(cells => ({ cells: cells.map(text) })),
  querySelector: () => null,
});
const nodes = {};
const document = { querySelector: selector => nodes[selector] ?? null, querySelectorAll: () => [] };
`+test.dom+`
async function atLogin() { return false; }
const page = {
  async click() {},
  async waitForFunction() {},
  // 第 0 页的探测照常通过；之后 billingView 一直读不出来，只有诊断函数真的在合成页面上跑。
  async evaluate(fn, arg) {
    if (fn === billingView) return arg.pageNumber === 0 ? {} : null;
    return fn(arg);
  },
};
async function lookupTask() { return null; }
`)
			var reason string
			_ = json.Unmarshal(reply["reason"], &reason)
			if reply.state() != "billing_unavailable" || reason != test.reason || string(reply["page"]) != "1" {
				t.Fatal(string(reply["state"]), reason, string(reply["page"]))
			}
		})
	}
}

func TestSpendingOnlyFinishesNewSpaces(t *testing.T) {
	for _, tc := range []struct {
		name      string
		newSpace  string
		wantCalls int
		wantSpace bool
	}{
		{"closes newly created space", "true", 2, false},
		{"keeps reused space", "false", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			calls := filepath.Join(bin, "calls")
			installBrowserHook(t, stubSpec{
				Kind:       "browser",
				RecordFile: calls,
				Append:     true,
				Rules: []stubRule{
					{ContainsLine: `"card_origin"`, Reply: `{"state":"ok","records":[],"space":8,"new_space":` + tc.newSpace + `}`},
				},
				Default: stubRule{Reply: `{"state":"finished"}`},
			})
			t.Setenv("PATH", bin)

			reply := readResult(t, 0, "spending", "--days=1")
			if _, leaked := reply["new_space"]; leaked {
				t.Fatalf("new_space leaked: %v", reply)
			}
			_, hasSpace := reply["space"]
			if hasSpace != tc.wantSpace {
				t.Fatalf("space present = %v, want %v: %v", hasSpace, tc.wantSpace, reply)
			}
			raw, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) != tc.wantCalls {
				t.Fatalf("browser calls = %d, want %d: %v", len(lines), tc.wantCalls, lines)
			}
		})
	}
}

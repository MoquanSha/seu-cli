package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Synthetic stand-ins for the page APIs the embedded script touches.
const networkFixture = `
const emit = () => {};
const input = { report: "bills", space: null, resume: false };
async function lookupTask() { return null; }
let atLoginReply = false;
async function atLogin() { return atLoginReply; }
const opened = [];
async function open(_page, url) { opened.push(url); }
let location = { origin: "https://selfservice.seu.edu.cn", pathname: "/Self/bill/monthPay" };
let document = null;

const stub = (text, attrs = {}, children = {}) => ({
  textContent: text,
  getAttribute: name => (name in attrs ? attrs[name] : null),
  querySelectorAll: selector => children[selector] ?? [],
  querySelector: selector => (children[selector] ?? [])[0] ?? null,
  getClientRects: () => [{ width: 1, height: 1 }],
});
const makeDocument = map => ({
  querySelector: selector => map[selector] ?? null,
  querySelectorAll: selector => map[selector] ?? [],
});

function tableDocument({ table, headers, rows, info, active, control, loading = false }) {
  const loadingNode = loading === true ? [stub("加载中")]
    : loading === "hidden" ? [{ ...stub("加载中"), getClientRects: () => [] }]
      : [];
  return makeDocument({
    ".fixed-table-loading": loadingNode,
    [table]: stub("", {}, {
      "thead th": headers.map(text => stub(text)),
      "tbody tr": rows.map(cells => stub("", {}, {
        td: cells.map(cell => typeof cell === "string"
          ? stub(cell)
          : stub(cell.text, { colspan: cell.colspan })),
      })),
    }),
    ".fixed-table-pagination .pagination-info": info === null ? null : stub(info),
    ".fixed-table-pagination .page-number.active": active === null ? null : stub(String(active)),
    "select#year": control === null ? null : { value: control },
    "input#dtp-1": control === null ? null : { value: control },
  });
}

// The real dashboard puts the billing label in a cell whose parent's next
// sibling holds the value, and nests .row inside .row, so ".row" matches the
// label twice while the exact "计费方式：" text stays unique.
function dashboardDocument({ blocks, method, nestedRows = false, methodLabel = "计费方式：" }) {
  const labels = [];
  const rows = [];
  if (method !== null) {
    const span = stub(method);
    const valueCell = {
      querySelector: selector => (selector === "span" ? span : null),
      querySelectorAll: selector => (selector === "span" ? [span] : []),
    };
    const label = stub(methodLabel);
    label.parentElement = { nextElementSibling: valueCell };
    labels.push(label);
    const row = {
      querySelector: () => null,
      querySelectorAll: selector => (selector === "*" ? labels : []),
    };
    rows.push(row);
    if (nestedRows) rows.push(row);
  }
  return makeDocument({
    "dl": blocks.map(block => stub("", {}, {
      dd: [stub(block.label)],
      dt: [stub(block.value, {}, {
        "small.unit": block.unit === null ? [] : [stub(block.unit)],
      })],
    })),
    ".row": rows,
    "label": labels,
  });
}
`

// networkScript runs the embedded script against a synthetic page and decodes
// the JSON line the scenario prints.
func networkScript(t *testing.T, scenario string) object {
	t.Helper()
	output := runNodeScript(t, networkFixture+readNetwork+"\n"+scenario, nil)
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

const networkTableSetup = `
const spec = networkSpecs[REPORT];
location = { origin: spec.origin, pathname: spec.path };
`

const networkTableProbe = `
const view = tableView(spec);
const shaped = view?.ready ? shapeNetwork(view, spec) : null;
console.log(JSON.stringify({
  ready: view?.ready ?? null,
  state: shaped?.state ?? null,
  field: shaped?.[spec.field] ?? null,
  page: shaped?.page ?? null,
  pagination: shaped?.pagination ?? null,
  records: shaped?.records ?? null,
  headers: shaped?.headers ?? null,
  rows: view?.rows?.length ?? null,
}));
`

// The page state must exist before the probe reads it.
func networkTable(t *testing.T, report, setup string) object {
	t.Helper()
	head := strings.ReplaceAll(networkTableSetup, "REPORT", `"`+report+`"`)
	return networkScript(t, head+setup+networkTableProbe)
}

func TestNetworkBillsTable(t *testing.T) {
	setup := `
document = tableDocument({
  table: spec.table,
  headers: spec.headers,
  rows: Array.from({ length: 5 }, (_, row) =>
    Array.from({ length: 8 }, (_, column) => "行" + row + "列" + column)),
  info: "显示第 1 到第 5 条记录，总共 12 条记录",
  active: 1,
  control: "2026",
});
`
	reply := networkTable(t, "bills", setup)
	if reply["ready"] != true || reply["state"] != "ok" || reply["rows"] != float64(5) {
		t.Fatal(reply)
	}
	if reply["field"] != "2026" || reply["page"] != float64(1) {
		t.Fatal(reply)
	}
	pagination := object(reply["pagination"].(map[string]any))
	if pagination["from"] != float64(1) || pagination["to"] != float64(5) || pagination["total"] != float64(12) {
		t.Fatal(pagination)
	}
	records := reply["records"].([]any)
	first := object(records[0].(map[string]any))
	if len(records) != 5 || len(first) != 8 || first["bill_start"] != "行0列0" || first["issued_at"] != "行0列7" {
		t.Fatal(records)
	}
	for _, key := range []string{"bill_end", "plan", "base_rent", "usage_charge", "used_minutes", "used_traffic_mb"} {
		if _, present := first[key]; !present {
			t.Fatalf("missing column %q in %v", key, first)
		}
	}
}

func TestNetworkEnglishTables(t *testing.T) {
	for _, report := range []string{"bills", "topups"} {
		t.Run(report, func(t *testing.T) {
			const setup = `
const headers = [...spec.englishHeaders];
if (MIXED) headers[0] = spec.headers[0];
document = tableDocument({
  table: spec.table, headers,
  rows: [Array.from({ length: spec.columns }, (_, index) => String(index))],
  info: "显示第 1 到第 1 条记录，总共 1 条记录", active: 1, control: "test",
});`
			for _, scenario := range []struct {
				mixed string
				state string
			}{{"false", "ok"}, {"true", "structure_mismatch"}} {
				reply := networkTable(t, report, strings.ReplaceAll(setup, "MIXED", scenario.mixed))
				if reply["state"] != scenario.state {
					t.Fatal(reply)
				}
			}
		})
	}
}

// The live bills line keeps 第 after 到: "显示第 1 到第 5 条记录，总共 12 条记录".
func TestNetworkBillsPaginationLine(t *testing.T) {
	for _, test := range []struct {
		name string
		info string
		ok   bool
	}{
		{"second 第 present", "显示第 1 到第 5 条记录，总共 12 条记录", true},
		{"second 第 missing", "显示第 1 到 5 条记录，总共 12 条记录", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := networkTable(t, "bills", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: Array.from({ length: 5 }, () => Array.from({ length: 8 }, () => "值")),
  info: "`+test.info+`", active: 1, control: "2026",
});
`)
			if reply["ready"] != test.ok {
				t.Fatalf("ready = %v, want %v: %v", reply["ready"], test.ok, reply)
			}
			if !test.ok {
				return
			}
			pagination := object(reply["pagination"].(map[string]any))
			if reply["state"] != "ok" || pagination["from"] != float64(1) ||
				pagination["to"] != float64(5) || pagination["total"] != float64(12) {
				t.Fatal(reply)
			}
		})
	}
}

func TestNetworkTopupsTable(t *testing.T) {
	setup := `
document = tableDocument({
  table: spec.table,
  headers: spec.headers,
  rows: [["2026-11-20 10:00", "20.00", "微信支付", "终端甲", "备注甲"]],
  info: "显示第 1 到第 1 条记录，总共 1 条记录",
  active: 1,
  control: "2026-11-01 至 2026-12-03",
});
`
	reply := networkTable(t, "topups", setup)
	if reply["ready"] != true || reply["state"] != "ok" || reply["field"] != "2026-11-01 至 2026-12-03" {
		t.Fatal(reply)
	}
	records := reply["records"].([]any)
	first := object(records[0].(map[string]any))
	if len(records) != 1 || len(first) != 3 {
		t.Fatalf("expected only the first three columns, got %v", records)
	}
	if first["paid_at"] != "2026-11-20 10:00" || first["amount"] != "20.00" || first["payment_type"] != "微信支付" {
		t.Fatal(first)
	}
	for _, hidden := range []string{"terminal", "note"} {
		if _, present := first[hidden]; present {
			t.Fatalf("column %q must not be reported: %v", hidden, first)
		}
	}
}

func TestNetworkTableEmptyResult(t *testing.T) {
	setup := `
document = tableDocument({
  table: spec.table,
  headers: spec.headers,
  rows: [[{ text: "没有找到匹配的记录", colspan: 5 }]],
  info: "显示第 0 到第 0 条记录，总共 0 条记录",
  active: null,
  control: "2026-11-01 至 2026-12-03",
});
`
	reply := networkTable(t, "topups", setup)
	if reply["ready"] != true || reply["state"] != "ok" || reply["page"] != nil {
		t.Fatal(reply)
	}
	pagination := object(reply["pagination"].(map[string]any))
	if pagination["total"] != float64(0) || len(reply["records"].([]any)) != 0 {
		t.Fatal(reply)
	}
}

// The live empty topups page shows the colspan row with literal null counters
// and no active page; the loading layer is hidden, not the empty marker.
func TestNetworkTopupsEmptyResultWithoutCounters(t *testing.T) {
	setup := `
document = tableDocument({
  table: spec.table,
  headers: spec.headers,
  rows: [[{ text: "没有找到匹配的记录", colspan: 5 }]],
  info: "显示第 1 到第 null 条记录，总共 null 条记录",
  active: null,
  loading: "hidden",
  control: "2026-11-01 至 2026-12-03",
});
`
	reply := networkTable(t, "topups", setup)
	if reply["ready"] != true || reply["state"] != "ok" || reply["page"] != nil {
		t.Fatalf("null counters with the empty marker must be a result: %v", reply)
	}
	if reply["rows"] != float64(1) {
		t.Fatalf("the empty marker row must still be seen: %v", reply)
	}
	pagination := object(reply["pagination"].(map[string]any))
	if pagination["to"] != nil || pagination["total"] != nil {
		t.Fatalf("absent page counters must stay null: %v", pagination)
	}
	if records := reply["records"].([]any); len(records) != 0 {
		t.Fatalf("an empty result must not carry records: %v", records)
	}
}

func TestNetworkTableRejectsPlaceholders(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup string
		want  any
	}{
		{"loading mask", `
document = tableDocument({
  table: spec.table, headers: spec.headers, loading: true,
  rows: [[{ text: "没有找到匹配的记录", colspan: 5 }]],
  info: "显示第 0 到第 0 条记录，总共 0 条记录", active: null, control: "2026-11-01 至 2026-12-03",
});`, false},
		{"loading mask over null counters", `
document = tableDocument({
  table: spec.table, headers: spec.headers, loading: true,
  rows: [[{ text: "没有找到匹配的记录", colspan: 5 }]],
  info: "显示第 1 到第 null 条记录，总共 null 条记录", active: null, control: "2026-11-01 至 2026-12-03",
});`, false},
		{"loading placeholder row", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [[{ text: "正在努力地加载数据中，请稍候……", colspan: 5 }]],
  info: "显示第 0 到第 0 条记录，总共 0 条记录", active: null, control: "2026-11-01 至 2026-12-03",
});`, false},
		{"no body rows", `
document = tableDocument({
  table: spec.table, headers: spec.headers, rows: [],
  info: "显示第 0 到第 0 条记录，总共 0 条记录", active: null, control: "2026-11-01 至 2026-12-03",
});`, false},
		{"missing pagination info", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [["2026-11-20 10:00", "20.00", "微信支付", "终端甲", "备注甲"]],
  info: null, active: 1, control: "2026-11-01 至 2026-12-03",
});`, false},
		{"placeholder mixed with records", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [
    [{ text: "没有找到匹配的记录", colspan: 5 }],
    ["2026-11-20 10:00", "20.00", "微信支付", "终端甲", "备注甲"],
  ],
  info: "显示第 1 到第 1 条记录，总共 1 条记录", active: 1, control: "2026-11-01 至 2026-12-03",
});`, false},
		{"short data row", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [["2026-11-20 10:00", "20.00", "微信支付"]],
  info: "显示第 1 到第 1 条记录，总共 1 条记录", active: 1, control: "2026-11-01 至 2026-12-03",
});`, false},
		{"missing active page", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [["2026-11-20 10:00", "20.00", "微信支付", "终端甲", "备注甲"]],
  info: "显示第 1 到第 1 条记录，总共 1 条记录", active: null, control: "2026-11-01 至 2026-12-03",
});`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := networkTable(t, "topups", test.setup)
			if reply["ready"] != test.want || reply["state"] != nil {
				t.Fatalf("placeholder treated as a result: %v", reply)
			}
		})
	}
}

func TestNetworkTableStructureMismatch(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup string
	}{
		{"unexpected headers", `
document = tableDocument({
  table: spec.table, headers: ["交费时间", "金额", "类型", "受理终端", "备注"],
  rows: [["2026-11-20 10:00", "20.00", "微信支付", "终端甲", "备注甲"]],
  info: "显示第 1 到第 1 条记录，总共 1 条记录", active: 1, control: "2026-11-01 至 2026-12-03",
});`},
		{"row count disagrees with pagination", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [["2026-11-20 10:00", "20.00", "微信支付", "终端甲", "备注甲"]],
  info: "显示第 1 到第 5 条记录，总共 5 条记录", active: 1, control: "2026-11-01 至 2026-12-03",
});`},
		{"empty marker with a nonzero total", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [[{ text: "没有找到匹配的记录", colspan: 5 }]],
  info: "显示第 0 到第 0 条记录，总共 3 条记录", active: null, control: "2026-11-01 至 2026-12-03",
});`},
		{"empty marker with a positive total and an active page", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [[{ text: "没有找到匹配的记录", colspan: 5 }]],
  info: "显示第 0 到第 0 条记录，总共 3 条记录", active: 1, control: "2026-11-01 至 2026-12-03",
});`},
		{"missing year control", `
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [["2026-11-20 10:00", "20.00", "微信支付", "终端甲", "备注甲"]],
  info: "显示第 1 到第 1 条记录，总共 1 条记录", active: 1, control: null,
});`},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := networkTable(t, "topups", test.setup)
			if reply["ready"] != true || reply["state"] != "structure_mismatch" {
				t.Fatalf("expected structure_mismatch, got %v", reply)
			}
		})
	}
}

func TestNetworkTableRejectsForeignPages(t *testing.T) {
	reply := networkTable(t, "topups", `
location = { origin: "https://selfservice.seu.edu.cn", pathname: "/Self/bill/monthPay" };
document = tableDocument({
  table: spec.table, headers: spec.headers,
  rows: [["2026-11-20 10:00", "20.00", "微信支付", "终端甲", "备注甲"]],
  info: "显示第 1 到第 1 条记录，总共 1 条记录", active: 1, control: "2026-11-01 至 2026-12-03",
});
`)
	if reply["ready"] != nil || reply["state"] != nil {
		t.Fatalf("a page from another path was accepted: %v", reply)
	}
}

const networkSummarySetup = `
const spec = networkSpecs.summary;
location = { origin: "https://selfservice.seu.edu.cn", pathname: "/Self/dashboard" };
`

const networkSummaryProbe = `
const view = summaryView(spec);
const shaped = view?.ready ? shapeNetwork(view, spec) : null;
console.log(JSON.stringify({
  ready: view?.ready ?? null,
  state: shaped?.state ?? null,
  used_traffic: shaped?.used_traffic ?? null,
  balance: shaped?.balance ?? null,
  billing_method: shaped?.billing_method ?? null,
}));
`

func TestNetworkSummary(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup string
		ready any
		state any
	}{
		{"readable dashboard", `
document = dashboardDocument({
  blocks: [
    { label: "已用流量", value: "12.34M", unit: "M" },
    { label: "账户余额", value: "5.67元", unit: "元" },
  ],
  method: "按时长计费",
});`, true, "ok"},
		{"still loading", `
document = dashboardDocument({
  blocks: [{ label: "已用流量", value: "12.34M", unit: "M" }],
  method: "按时长计费",
});`, false, nil},
		{"missing unit", `
document = dashboardDocument({
  blocks: [
    { label: "已用流量", value: "12.34", unit: null },
    { label: "账户余额", value: "5.67元", unit: "元" },
  ],
  method: "按时长计费",
});`, true, "structure_mismatch"},
		{"missing billing method", `
document = dashboardDocument({
  blocks: [
    { label: "已用流量", value: "12.34M", unit: "M" },
    { label: "账户余额", value: "5.67元", unit: "元" },
  ],
  method: null,
});`, true, "structure_mismatch"},
		{"non numeric value", `
document = dashboardDocument({
  blocks: [
    { label: "已用流量", value: "--M", unit: "M" },
    { label: "账户余额", value: "5.67元", unit: "元" },
  ],
  method: "按时长计费",
});`, true, "structure_mismatch"},
		{"foreign path", `
location = { origin: "https://selfservice.seu.edu.cn", pathname: "/Self/bill/monthPay" };
document = dashboardDocument({
  blocks: [
    { label: "已用流量", value: "12.34M", unit: "M" },
    { label: "账户余额", value: "5.67元", unit: "元" },
  ],
  method: "按时长计费",
});`, nil, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := networkScript(t, networkSummarySetup+test.setup+networkSummaryProbe)
			if reply["ready"] != test.ready || reply["state"] != test.state {
				t.Fatalf("ready %v, state %v, got %v", test.ready, test.state, reply)
			}
			if test.state != "ok" {
				return
			}
			used := object(reply["used_traffic"].(map[string]any))
			balance := object(reply["balance"].(map[string]any))
			if used["value"] != "12.34" || used["unit"] != "M" || balance["value"] != "5.67" || balance["unit"] != "元" {
				t.Fatalf("units were not preserved verbatim: %v", reply)
			}
			if reply["billing_method"] != "按时长计费" {
				t.Fatal(reply)
			}
		})
	}
}

func TestNetworkEnglishSummary(t *testing.T) {
	reply := networkScript(t, networkSummarySetup+`
document = dashboardDocument({
  blocks: [
    { label: "Used Flow", value: "12.34M", unit: "M" },
    { label: "Balance", value: "5.67￥", unit: "￥" },
  ],
  method: "Package", methodLabel: "Charge type：",
});`+networkSummaryProbe)
	if reply["state"] != "ok" || reply["billing_method"] != "Package" ||
		!reflect.DeepEqual(reply["used_traffic"], map[string]any{"value": "12.34", "unit": "M"}) ||
		!reflect.DeepEqual(reply["balance"], map[string]any{"value": "5.67", "unit": "￥"}) {
		t.Fatal(reply)
	}
}

// The dashboard nests .row inside .row, which used to make the billing lookup
// find two rows; the unique "计费方式：" label must still resolve its value.
func TestNetworkSummaryNestedBillingRows(t *testing.T) {
	reply := networkScript(t, networkSummarySetup+`
document = dashboardDocument({
  blocks: [
    { label: "已用流量", value: "12.34M", unit: "M" },
    { label: "账户余额", value: "5.67元", unit: "元" },
  ],
  method: "按时长计费",
  nestedRows: true,
});
`+networkSummaryProbe)
	if reply["ready"] != true || reply["state"] != "ok" || reply["billing_method"] != "按时长计费" {
		t.Fatalf("nested rows obscured the billing method: %v", reply)
	}
}

func TestNetworkPageFlow(t *testing.T) {
	const probe = `
const spec = networkSpecs.bills;
const page = {
  async waitForFunction() {},
  async evaluate(fn) {
    if (fn === tableView) return VIEW;
    if (fn === tableReady) return true;
    return { origin: WHERE.origin, path: WHERE.path };
  },
};
const result = await readNetworkPage(page, spec);
console.log(JSON.stringify({
  state: result.state, origin: result.origin ?? null, path: result.path ?? null, opened,
}));
`
	for _, test := range []struct {
		name         string
		view, where  string
		login        bool
		state        string
		origin, path string
	}{
		{
			name: "readable page", view: `{ ready: true, headers: spec.headers, from: 1, to: 1, total: 1,
  page: 1, empty: false, rows: [["起", "止", "套餐", "0.00", "1.00", "10", "20", "出账"]], field: "2026" }`,
			where: `{ origin: spec.origin, path: spec.path }`, state: "ok",
		},
		{
			name: "never loaded", view: "null", where: `{ origin: spec.origin, path: spec.path }`,
			state: "page_unverified", origin: "https://selfservice.seu.edu.cn", path: "/Self/bill/monthPay",
		},
		{
			name: "still loading", view: `{ ready: false }`, where: `{ origin: spec.origin, path: spec.path }`,
			state: "unavailable",
		},
		{
			name: "login page", view: "null", where: `{ origin: "https://auth.seu.edu.cn", path: "/authserver/login" }`,
			login: true, state: "login_required",
		},
		{
			name: "unexpected final page", view: "null", where: `{ origin: "https://i.seu.edu.cn", path: "/" }`,
			state: "page_unverified", origin: "https://i.seu.edu.cn", path: "/",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			scenario := strings.ReplaceAll(probe, "VIEW", test.view)
			scenario = strings.ReplaceAll(scenario, "WHERE", test.where)
			if test.login {
				scenario = "atLoginReply = true;\n" + scenario
			}
			reply := networkScript(t, scenario)
			if reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
			opened, _ := reply["opened"].([]any)
			if len(opened) != 1 || opened[0] != "https://selfservice.seu.edu.cn/Self/bill/monthPay" {
				t.Fatalf("unexpected navigation target: %v", reply)
			}
			if test.state == "page_unverified" && (reply["origin"] != test.origin || reply["path"] != test.path) {
				t.Fatal(reply)
			}
		})
	}
}

func stubNetworkBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installBrowserHook(t, stubSpec{
		Kind:       "browser",
		RecordFile: calls,
		Append:     true,
		Default:    stubRule{Reply: reply},
	})
	t.Setenv("PATH", bin)
	return calls
}

const networkStubReply = `{"state":"ok","used_traffic":{"value":"12.34","unit":"M"},` +
	`"balance":{"value":"5.67","unit":"元"},"billing_method":"按时长计费",` +
	`"year":"2026","range":"2026-11-01 至 2026-12-03","page":1,` +
	`"pagination":{"from":1,"to":1,"total":1},"records":[]}`

func TestNetworkSessionInput(t *testing.T) {
	for _, test := range []struct {
		name  string
		flags []string
		input string
	}{
		{"default", nil, `{"report":"summary","resume":false,"space":null}`},
		{"bills", nil, `{"report":"bills","resume":false,"space":null}`},
		{"topups", nil, `{"report":"topups","resume":false,"space":null}`},
		{"space only", []string{"--space", "8"}, `{"report":"summary","resume":false,"space":8}`},
		{"resume with space", []string{"--resume", "--space", "08"}, `{"report":"summary","resume":true,"space":8}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubNetworkBrowser(t, networkStubReply)
			report := "summary"
			if test.name == "bills" || test.name == "topups" {
				report = test.name
			}
			if reply := readResult(t, 0, append([]string{"network", report}, test.flags...)...); reply["state"] != "ok" {
				t.Fatal(reply)
			}
			got, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if want := "const input = " + test.input + ";\n"; string(got) != want {
				t.Fatalf("browser input = %q, want %q", got, want)
			}
		})
	}
}

func TestNetworkSessionUsage(t *testing.T) {
	for _, report := range []string{"summary", "bills", "topups"} {
		for _, test := range []struct {
			name        string
			flags       []string
			diagnostics []string
		}{
			{"resume without space", []string{"--resume"}, []string{"--resume", "--space"}},
			{"zero space", []string{"--space", "0"}, []string{"--space", "正整数"}},
			{"negative space", []string{"--space=-1"}, []string{"--space", "正整数"}},
		} {
			t.Run(report+"/"+test.name, func(t *testing.T) {
				calls := stubNetworkBrowser(t, networkStubReply)
				code, output, stderr := invoke(append([]string{"network", report}, test.flags...)...)
				if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("expected no browser call, stat %q returned %v", calls, err)
				}
				if code != 2 || output != "" {
					t.Errorf("expected usage error, got status %d, stdout %q, stderr %q", code, output, stderr)
				}
				for _, diagnostic := range test.diagnostics {
					if !strings.Contains(stderr, diagnostic) {
						t.Errorf("expected stderr to mention %q, got %q", diagnostic, stderr)
					}
				}
			})
		}
	}
	code, output, stderr := invoke("network")
	if code != 2 || output != "" || !strings.Contains(stderr, "子命令") {
		t.Fatalf("bare group: status %d, stdout %q, stderr %q", code, output, stderr)
	}
}

func TestNetworkFailureStates(t *testing.T) {
	for _, test := range []struct {
		name   string
		reply  string
		status int
		state  string
	}{
		{"login required", `{"state":"login_required","space":8}`, 1, "login_required"},
		{"page unverified", `{"state":"page_unverified","origin":"https://i.seu.edu.cn","path":"/"}`, 1, "page_unverified"},
		{"structure mismatch", `{"state":"structure_mismatch"}`, 1, "structure_mismatch"},
		{"unavailable", `{"state":"unavailable"}`, 1, "unavailable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubNetworkBrowser(t, test.reply)
			if reply := readResult(t, test.status, "network", "bills"); reply["state"] != test.state {
				t.Fatal(reply)
			}
		})
	}

	stubNetworkBrowser(t, `{"state":"ok","year":"2026"}`)
	if reply := readResult(t, 1, "network", "bills"); reply["state"] != "error" {
		t.Fatalf("an unverifiable reply must not succeed: %v", reply)
	}
}

func TestNetworkSchema(t *testing.T) {
	group := readResult(t, 0, "schema", "network")
	paths := []string{}
	reports := []string{}
	for _, entry := range group["commands"].([]any) {
		spec := object(entry.(map[string]any))
		path := spec["command"].([]any)
		if len(path) < 2 || path[0] != "network" {
			t.Fatalf("unexpected schema entry: %v", spec)
		}
		if len(path) == 2 && (path[1] == "summary" || path[1] == "bills" || path[1] == "topups") {
			if spec["authentication"] != "browser_session" || spec["effect"] != "read" {
				t.Fatalf("unexpected report schema: %v", spec)
			}
			reports = append(reports, path[1].(string))
		} else {
			name := path[1].(string)
			if len(path) > 2 {
				name += " " + strings.Join(anyStrings(path[2:]), " ")
			}
			paths = append(paths, name)
		}
	}
	if !slices.Equal(reports, []string{"summary", "bills", "topups"}) {
		t.Fatalf("unexpected reports: %v", reports)
	}
	for _, expected := range []string{"login", "logout", "status", "doctor", "service start", "service stop", "service status", "config auto-login"} {
		if !slices.Contains(paths, expected) {
			t.Errorf("missing network schema command %q in %v", expected, paths)
		}
	}
	summary := readResult(t, 0, "schema", "network", "summary")
	command := summary["command"].([]any)
	if summary["state"] != "ok" || summary["effect"] != "read" ||
		len(command) != 2 || command[0] != "network" || command[1] != "summary" {
		t.Fatal(summary)
	}
}

func anyStrings(values []any) []string {
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = value.(string)
	}
	return result
}

func TestNetworkEnglishTablePaginationAndEmptyMarker(t *testing.T) {
	filled := networkScript(t, `
const spec = networkSpecs.topups;
location = { origin: spec.origin, pathname: spec.path };
document = tableDocument({
  table: spec.table,
  headers: spec.englishHeaders,
  rows: [["2026-12-01 10:00:00", "50.00", "Online", "Web", ""]],
  info: "Showing 1 to 1 of 1 rows",
  active: 1,
  control: "2026-01-01 - 2026-12-31",
});
console.log(JSON.stringify({ ready: tableReady(spec), result: shapeNetwork(tableView(spec), spec) }));
`)
	if filled["ready"] != true {
		t.Fatalf("english pagination must be ready: %v", filled)
	}
	res := filled["result"].(map[string]any)
	if res["state"] != "ok" || len(res["records"].([]any)) != 1 {
		t.Fatalf("unexpected english table result: %v", res)
	}

	empty := networkScript(t, `
const spec = networkSpecs.bills;
location = { origin: spec.origin, pathname: spec.path };
document = tableDocument({
  table: spec.table,
  headers: spec.englishHeaders,
  rows: [[{ text: "No matching records found", colspan: spec.columns }]],
  info: "Showing null to null of null rows",
  active: null,
  control: "2026",
});
console.log(JSON.stringify({ ready: tableReady(spec), result: shapeNetwork(tableView(spec), spec) }));
`)
	if empty["ready"] != true {
		t.Fatalf("english empty marker must be ready: %v", empty)
	}
	emptyRes := empty["result"].(map[string]any)
	if emptyRes["state"] != "ok" || len(emptyRes["records"].([]any)) != 0 {
		t.Fatalf("unexpected english empty result: %v", emptyRes)
	}
}

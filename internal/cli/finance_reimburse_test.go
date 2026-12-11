package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// 守卫：脚本只能是只读的，菜单只能切到允许的那几个。
// ---------------------------------------------------------------------------

func reimburseScriptSource(t *testing.T) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("browser", "reimburse.js"))
	if err != nil {
		t.Fatal(err)
	}
	return string(source)
}

// 任何会改页面、改数据或发请求的调用方式，一个都不许出现。
var reimburseForbiddenPatterns = []string{
	`\.click\s*\(`, `\.submit\s*\(`, `\bsubmit\s*\(`, `dispatchEvent`, `\.value\b`, `\.checked\b`,
	`\.selectedIndex\s*=[^=]`, `setAttribute`, `innerHTML`, `outerHTML`, `insertAdjacent`, `document\.write`,
	`\bfetch\s*\(`, `XMLHttpRequest`, `\.type\s*\(`, `\.fill\s*\(`, `\.press\s*\(`, `\.select\s*\(`,
	`\.hover\s*\(`, `\.check\s*\(`, `\.uncheck\s*\(`, `\.tap\s*\(`, `\.remove\s*\(`, `\.focus\s*\(`,
	`\.blur\s*\(`, `\.keyboard`, `\.mouse`, `\.drag`, `\.upload\s*\(`, `\.download\s*\(`, `\.goto\b`,
	`\bform\.`, `location\.href\s*=`, `location\.assign`, `location\.replace`, `\.waitForEvent`,
	`\brequest\s*\(`, `\.evaluate\s*\(\s*function`,
}

// 写操作相关的按钮名与输入框标签：只允许出现在「列名声明」那一行里
// （报销单表里本来就有「预约日期」「打印标识」这样的列名）。
var reimburseForbiddenWords = []string{
	"提交", "审批", "冲销", "预约", "删除", "打印", "验证码", "获取验证码", "确定", "密码", "口令",
	"维护", "修改", "认证",
}

// 列名声明行：["表头文字", "字段名"],  —— 只有这种行可以带写操作相关的字样。
var reimburseColumnLine = regexp.MustCompile(`^\s*\["[^"]*", "[A-Za-z0-9_]+"\],?\s*$`)

// 唯一允许的 iframe 地址切换：把菜单项的地址交给 iframe，等同于菜单切换。
var reimburseFrameNavigateLine = regexp.MustCompile(`^\s*frame\.src = args\.url;\s*$`)

var reimburseAllowedCodes = []string{"WF_CWBS", "WF_YB6", "YBX"}
var reimburseAllowedPaths = []string{
	"/WFManager/home2.jsp", "/WF_YB6/main2.jsp", "/WF_CWBS/main2.jsp", "/YBX/main2.jsp",
}

func TestReimburseScriptNeverClicksSubmitsOrFills(t *testing.T) {
	source := reimburseScriptSource(t)
	for _, pattern := range reimburseForbiddenPatterns {
		if found := regexp.MustCompile(pattern).FindString(source); found != "" {
			t.Errorf("reimburse.js 出现了写操作相关的调用 %q（%s）：只读边界不允许", found, pattern)
		}
	}
	for number, line := range strings.Split(source, "\n") {
		if !reimburseColumnLine.MatchString(line) {
			for _, word := range reimburseForbiddenWords {
				if strings.Contains(line, word) {
					t.Errorf("reimburse.js:%d 提到了写操作相关的字样 %q：%s", number+1, word, strings.TrimSpace(line))
				}
			}
		}
	}
	// 菜单项地址只交给 iframe 的 src，而且只有这一处。
	assignments := regexp.MustCompile(`\.src\s*=`).FindAllString(source, -1)
	if len(assignments) != 1 {
		t.Fatalf("iframe 地址切换只能有一处，实得 %d 处", len(assignments))
	}
	for number, line := range strings.Split(source, "\n") {
		if strings.Contains(line, ".src") && !reimburseFrameNavigateLine.MatchString(line) {
			t.Errorf("reimburse.js:%d 的 src 赋值不在允许的那一行：%s", number+1, strings.TrimSpace(line))
		}
	}
	// 不读真实钥匙串、不自己判登录。
	for _, forbidden := range []string{"keychain", "security ", "password", "type=\"password\"", "agentDelegatedToUser"} {
		if strings.Contains(source, forbidden) {
			t.Errorf("reimburse.js 出现了 %q", forbidden)
		}
	}
}

func TestReimburseScriptOnlySwitchesAllowedMenus(t *testing.T) {
	source := reimburseScriptSource(t)
	if !strings.Contains(source, `const reimburseMenuFunction = "navToPrj";`) {
		t.Fatal("菜单切换必须走平台自己的 navToPrj")
	}
	if strings.Contains(source, "navToPrj(") {
		t.Fatal("不得直接调用 navToPrj：只能通过函数名间接调用，代码也必须可核验")
	}
	found := map[string]bool{}
	for _, match := range regexp.MustCompile(`code: "([A-Za-z0-9_]+)"`).FindAllStringSubmatch(source, -1) {
		found[match[1]] = true
		if !slices.Contains(reimburseAllowedCodes, match[1]) {
			t.Errorf("reimburse.js 出现了不允许的菜单 code %q", match[1])
		}
	}
	for _, code := range reimburseAllowedCodes {
		if !found[code] {
			t.Errorf("reimburse.js 缺少菜单 code %q", code)
		}
	}
	for _, match := range regexp.MustCompile(`"(/[A-Za-z0-9_]+/[A-Za-z0-9_]+\.jsp)"`).FindAllStringSubmatch(source, -1) {
		if !slices.Contains(reimburseAllowedPaths, match[1]) {
			t.Errorf("reimburse.js 出现了不允许的页面地址 %q", match[1])
		}
	}
	// 「首页」与「退出」不是查询页，不许出现。
	for _, forbidden := range []string{`"home"`, "退出"} {
		if strings.Contains(source, forbidden) {
			t.Errorf("reimburse.js 出现了 %q", forbidden)
		}
	}
}

// 未实测的东西必须在脚本里如实声明，不许给个像样的值。
func TestReimburseScriptDeclaresUnverifiedSemantics(t *testing.T) {
	source := reimburseScriptSource(t)
	for _, required := range []string{
		`amount_unit: "unverified"`, `pagination_semantics: "unverified"`,
		`columns_source: declared ? "expected_labels" : "page_headers_unverified"`,
		`state: "menu_target_unverified"`, `state: "unverified"`,
	} {
		if !strings.Contains(source, required) {
			t.Errorf("reimburse.js 缺少 %q", required)
		}
	}
}

// ---------------------------------------------------------------------------
// node 合成台：顶层框架页 + 同源 iframe + jqGrid 表格，脚本按真实逻辑跑。
// ---------------------------------------------------------------------------

const reimburseFixture = `
const emitted = [];
const emit = value => emitted.push(value);
let input = { command: "reimbursements", history: false, "function": "", year: "", space: null, resume: false };
let atLoginReply = false;
async function atLogin() { return atLoginReply; }
const opened = [];
async function open(_page, url) { opened.push(url); if (globalThis.onOpen) globalThis.onOpen(url); return atLoginReply; }
let lookupReply = null;
async function lookupTask() { return lookupReply; }
const authHosts = ["auth.seu.edu.cn", "newids.seu.edu.cn", "ids.seu.edu.cn"];
let handedOff = 0;
const writes = { clicks: 0, submits: 0, filled: 0, requests: 0 };

class El {
  constructor(tag, attrs, children, text) {
    this.tagName = String(tag).toUpperCase();
    this.attrs = attrs || {};
    this.nodes = children || [];
    this.ownText = text || "";
    this.parent = null;
    for (const child of this.nodes) child.parent = this;
    this._document = null;
  }
  get children() { return this.nodes; }
  get className() { return this.attrs.class === undefined ? "" : String(this.attrs.class); }
  get id() { return this.attrs.id === undefined ? "" : String(this.attrs.id); }
  get selectedIndex() { return typeof this.attrs.selectedIndex === "number" ? this.attrs.selectedIndex : -1; }
  getAttribute(name) { return Object.prototype.hasOwnProperty.call(this.attrs, name) ? this.attrs[name] : null; }
  get textContent() { return this.ownText + this.children.map(child => child.textContent).join(""); }
  get innerText() { return this.textContent; }
  get contentDocument() { return this._document; }
  get src() { return this.attrs.src === undefined ? "" : String(this.attrs.src); }
  get offsetParent() {
    return Object.prototype.hasOwnProperty.call(this.attrs, "offsetParent") ? this.attrs.offsetParent : (this.parent ?? null);
  }
  set src(value) {
    this.attrs.src = String(value);
    if (globalThis.onFrameNavigate) globalThis.onFrameNavigate(this, String(value));
  }
  querySelectorAll(selector) { return matchAll(this, selector); }
  querySelector(selector) { return matchAll(this, selector)[0] ?? null; }
}

class Doc {
  constructor(url, body, readyState) {
    const parsed = new URL(url);
    this.location = { href: parsed.href, origin: parsed.origin, pathname: parsed.pathname, search: parsed.search };
    this.readyState = readyState || "complete";
    this.body = body;
    this.root = el("html", {}, [body]);
  }
  querySelectorAll(selector) { return matchAll(this.root, selector); }
  querySelector(selector) { return matchAll(this.root, selector)[0] ?? null; }
  getElementById(id) { return matchAll(this.root, "#" + id)[0] ?? null; }
}

function el(tag, attrs, children, text) { return new El(tag, attrs, children, text); }

function simple(node, selector) {
  const attr = selector.match(/\[([A-Za-z-]+)(?:="([^"]*)")?\]/);
  if (attr) {
    const got = node.getAttribute(attr[1]);
    if (got === null) return false;
    if (attr[2] !== undefined && String(got) !== attr[2]) return false;
  }
  const tag = selector.replace(/\[[^\]]*\]/g, "").replace(/[#.][A-Za-z0-9_-]+/g, "").trim();
  if (tag && tag !== "*" && node.tagName !== tag.toUpperCase()) return false;
  for (const id of selector.matchAll(/#([A-Za-z0-9_-]+)/g)) if (node.id !== id[1]) return false;
  for (const cls of selector.matchAll(/\.([A-Za-z0-9_-]+)/g)) {
    if (!String(node.className).split(/\s+/).includes(cls[1])) return false;
  }
  return true;
}

function matches(node, selector) {
  const parts = String(selector).split(/\s+/).filter(Boolean);
  if (!parts.length || !simple(node, parts[parts.length - 1])) return false;
  let ancestor = node.parent;
  for (let index = parts.length - 2; index >= 0; index--) {
    while (ancestor && !simple(ancestor, parts[index])) ancestor = ancestor.parent;
    if (!ancestor) return false;
    ancestor = ancestor.parent;
  }
  return true;
}

function matchAll(root, selector) {
  const groups = String(selector).split(",").map(part => part.trim()).filter(Boolean);
  const out = [];
  const walk = node => {
    for (const child of node.children) {
      if (groups.some(group => matches(child, group))) out.push(child);
      walk(child);
    }
  };
  walk(root);
  return out;
}

const th = (label, attrs) => el("th", attrs || {}, [], label);
const td = (value, attrs) => el("td", attrs || {}, [], value === undefined ? "" : value);
const tr = cells => el("tr", {}, cells);
const checkboxCell = () => el("td", {}, [el("input", { type: "checkbox" }, [], "")], "");
const cellOf = cell => {
  if (cell instanceof El) return cell;
  if (cell && typeof cell === "object") return td(cell.text, cell.attrs);
  return td(cell);
};
const headerOf = entry => {
  if (entry instanceof El) return entry;
  if (entry && typeof entry === "object") return th(entry.label, entry.attrs);
  return th(entry);
};

// jqGrid 的一组表：ui-jqgrid-htable（表头）+ ui-jqgrid-btable（数据），可选 ui-jqgrid-ftable（冻结列）。
// 表头表和实测一样带一行 0 单元格的 tbody 行；复选框列没有表头文字。
const jqgrid = options => {
  const headers = options.headers.map(headerOf);
  const rows = (options.rows || []).map(cells => cells.map(cellOf));
  if (options.checkbox) {
    headers.unshift(th(""));
    for (const cells of rows) cells.unshift(checkboxCell());
  }
  const headerTable = el("table", { class: "ui-jqgrid-htable" }, [
    el("thead", {}, [tr(headers)]),
    el("tbody", {}, [tr([])]),
  ]);
  const bodyTable = el("table", { class: "ui-jqgrid-btable", id: options.id || "grid" }, [
    el("tbody", {}, rows.map(cells => tr(cells))),
  ]);
  const nodes = [headerTable, bodyTable];
  if (options.frozen) {
    nodes.push(el("table", { class: "ui-jqgrid-ftable" }, [
      el("tbody", {}, options.frozen.map(cells => tr(cells.map(cellOf)))),
    ]));
  }
  return el("div", { class: "ui-jqgrid-view" }, nodes);
};

// 查询表单的布局表：有 thead 和 th，但每行单元格数与表头对不上，不是数据表。
const layoutTable = (headers, shapes) => el("table", {}, [
  el("thead", {}, [tr(headers.map(label => th(label)))]),
  el("tbody", {}, shapes.map(cells => tr(cells.map(cellOf)))),
]);

// 分页条：同样带 ui- 前缀，但不是 jqGrid 的数据表。
const pager = () => el("table", { class: "ui-pg-table" }, [
  el("tbody", {}, [tr([td("共 2 条"), td("1 / 1")])]),
]);

const frame = (src, doc) => {
  const node = el("iframe", { src }, []);
  node._document = doc;
  return node;
};
const platformOrigin = "https://caiwuchujf.seu.edu.cn";
const frameDoc = (path, children, readyState) =>
  new Doc(platformOrigin + path, el("body", {}, children), readyState);
const topDoc = frames => new Doc(platformOrigin + "/WFManager/home2.jsp", el("body", {}, frames));
const anchor = (label, href) => el("a", href === undefined ? {} : { href }, [], label);

const reimbursementHeaders = [
  "报销单号", "业务大类", "项目号", "填写日期", "摘要", "总金额", "状态",
  "实际报销人", "预约日期", "预约时间", "预约窗口", "打印标识", "业务类型",
];
const reimbursementRows = [
  ["BX-2026-0001", "测试大类", "P-001", "2026-01-02", "测试摘要", "1200.00", "已审核",
    "测试人甲", "2026-01-05", "09:00", "测试窗口", "已打印", "测试类型"],
  ["BX-2026-0002", "测试大类", "P-002", "2026-01-03", "测试摘要二", "300.50", "审核中",
    "测试人乙", "2026-01-06", "10:00", "测试窗口", "未打印", "测试类型"],
];
const projectHeaders = [
  "项目代码", "项目名称", "负责人", "年初数", "本年收入/预算", "本年支出", "本年调整",
  "预算执行率", "项目余额", "冻结数", "可用余额", "执行比例（%）", "执行数占比（%）",
  "创建时间", "操作", "实际可用数", "备注",
];
const projectRows = [[
  "X-001", "测试项目", "测试负责人", "1000.00", "2000.00", "500.00", "0.00",
  "25.00%", "1500.00", "0.00", "1500.00", "25.00", "10.00",
  "2026-01-01", "查看", "1500.00", "测试备注",
]];

let document = topDoc([]);
let location = document.location;

const page = { async evaluate(fn, args) { return await fn(args); } };
const task = {
  spaceId: 11,
  async tabs() { return [{ url: "about:blank", label: null, page: "p0" }]; },
  async pages() { return [page]; },
  async adopt() { return page; },
  page() { return page; },
  async handOff() { handedOff++; },
};

// 装一个平台：frames 是 code → { src, doc }，menu 是 code → 该 frame 里的菜单链接。
const installPlatform = (frames, menu) => {
  const nodes = {};
  const list = [];
  for (const code of Object.keys(frames)) {
    const node = frame(frames[code].src, frames[code].doc);
    nodes[code] = node;
    list.push(node);
  }
  document = topDoc(list);
  location = document.location;
  globalThis.navToPrj = code => {
    if (!nodes[code]) return;
    nodes[code]._document = frames[code].doc;
  };
  globalThis.onFrameNavigate = (node, url) => {
    const target = globalThis.frameDocs && globalThis.frameDocs[url];
    node._document = target || null;
  };
  if (menu) globalThis.menu = menu;
  return nodes;
};
`

// 线上脚本等满 20 秒才认定「数据不会再来了」。合成页面不会迟到，测试里把这个时限压短，
// 十几个失败场景就不必各等 20 秒。线上那一行必须恰好出现一次，否则这里直接失败：
// 数据晚到几秒是这个平台的常态，时限不能被悄悄调小，这一条检查同时把线上取值钉住。
const (
	reimburseWaitLine     = "const reimburseWaitMs = 20000;"
	reimburseTestWaitLine = "const reimburseWaitMs = 1500;"
)

func reimburseScriptForTests(t *testing.T) string {
	t.Helper()
	if strings.Count(readReimburse, reimburseWaitLine) != 1 {
		t.Fatalf("reimburse.js must declare its wait budget exactly once as %q", reimburseWaitLine)
	}
	return strings.Replace(readReimburse, reimburseWaitLine, reimburseTestWaitLine, 1)
}

func reimburseScript(t *testing.T, scenario string) object {
	t.Helper()
	output := runNodeScript(t, reimburseFixture+reimburseScriptForTests(t)+"\n"+scenario, nil)
	var reply object
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &reply); err != nil {
		t.Fatalf("decode %q: %v", output, err)
	}
	return reply
}

// 只读命令在任何情况下都不得产生写操作。
func assertReimburseReadOnly(t *testing.T, reply object) {
	t.Helper()
	writes, ok := reply["writes"].(map[string]any)
	if !ok {
		return
	}
	for _, key := range []string{"clicks", "submits", "filled", "requests"} {
		if value, _ := writes[key].(float64); value != 0 {
			t.Fatalf("只读命令产生了写操作 %s=%v：%v", key, value, reply)
		}
	}
}

func TestReimburseReadsReimbursementRows(t *testing.T) {
	reply := reimburseScript(t, `
const doc = frameDoc("/WF_YB6/main2.jsp", [
  layoutTable(reimbursementHeaders, [[], ["查询条件"], ["起", "止", "状态"], ["甲", "乙", "丙", "丁"]]),
  pager(),
  jqgrid({ id: "gridWF_YB6_110", checkbox: true, headers: reimbursementHeaders, rows: reimbursementRows }),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes, handedOff, opened }));
`)
	assertReimburseReadOnly(t, reply)
	if reply["handedOff"] != float64(0) || reply["opened"] != nil && len(reply["opened"].([]any)) != 0 {
		t.Fatalf("已在平台上时不该重新打开入口，也不该交回空间：%v", reply)
	}
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "ok" || body["command"] != "reimbursements" || body["view"] != "reimbursements" {
		t.Fatalf("unexpected reply: %v", body)
	}
	if body["menu_code"] != "WF_YB6" || body["amount_unit"] != "unverified" || body["pagination_semantics"] != "unverified" {
		t.Fatalf("menu code and unverified semantics must be reported: %v", body)
	}
	table := object(body["table"].(map[string]any))
	columns := table["columns"].([]any)
	if len(columns) != 13 {
		t.Fatalf("复选框列必须跳过，其余 13 列都要有：%v", columns)
	}
	first := object(columns[0].(map[string]any))
	if first["field"] != "bill_no" || first["label"] != "报销单号" {
		t.Fatalf("表头必须映射成字段名：%v", first)
	}
	rows := table["rows"].([]any)
	if len(rows) != 2 || table["empty"] != false {
		t.Fatalf("两行报销单：%v", table)
	}
	row := object(rows[0].(map[string]any))
	if row["bill_no"] != "BX-2026-0001" || row["total_amount"] != "1200.00" || row["status"] != "已审核" ||
		row["print_flag"] != "已打印" || row["appointment_date"] != "2026-01-05" {
		t.Fatalf("行数据必须按列对齐、原值输出：%v", row)
	}
	if len(row) != 13 {
		t.Fatalf("每行只能有映射出来的字段：%v", row)
	}
	skipped, _ := table["skipped_columns"].([]any)
	if len(skipped) != 1 || object(skipped[0].(map[string]any))["kind"] != "checkbox" {
		t.Fatalf("复选框列要记下来：%v", table)
	}
	if dropped, _ := table["dropped_duplicate_columns"].([]any); len(dropped) != 0 {
		t.Fatalf("没有重复列时不应丢列：%v", table)
	}
	if frozen := object(table["frozen_table"].(map[string]any)); frozen["tables"] != float64(0) {
		t.Fatalf("冻结列表的情况要如实报出：%v", table)
	}
	if table["columns_source"] != "expected_labels" {
		t.Fatalf("列名来自探查：%v", table)
	}
	notes, _ := body["notes"].([]any)
	if len(notes) < 4 {
		t.Fatalf("未实测的部分必须写在 note 里：%v", body)
	}
}

func TestReimburseReportsNoRecordsOnlyWithPageMarker(t *testing.T) {
	withMarker := reimburseScript(t, `
const doc = frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ id: "gridWF_YB6_110", headers: reimbursementHeaders, rows: [] }),
  el("div", { class: "ui-jqgrid-emptytext" }, [], "没有数据"),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, withMarker)
	body := object(withMarker["reply"].(map[string]any))
	if body["state"] != "no_records" {
		t.Fatalf("页面自己说没有数据才算服务端没有：%v", body)
	}
	table := object(body["table"].(map[string]any))
	if table["empty"] != true || table["empty_marker"] != "没有数据" || table["empty_marker_kind"] != "text" {
		t.Fatalf("空表必须带着页面自己的标记：%v", table)
	}

	// 有行但全是空格子、又没有页面标记：结构没读对，绝不能当成没有记录。
	blankRows := reimburseScript(t, `
const doc = frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ id: "gridWF_YB6_110", headers: reimbursementHeaders, rows: [reimbursementHeaders.map(() => "")] }),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, blankRows)
	failed := object(blankRows["reply"].(map[string]any))
	if failed["state"] != "structure_unverified" || failed["reason"] != "empty_without_marker" {
		t.Fatalf("有行却全空、又没有空标记，必须报结构未核验：%v", failed)
	}

	// 一行数据都没有（只有表头与占位行）：等满期限后按「无数据行」判空，并如实标出依据。
	noRows := reimburseScript(t, `
const doc = frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ id: "gridWF_YB6_110", headers: reimbursementHeaders, rows: [] }),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, noRows)
	empty := object(noRows["reply"].(map[string]any))
	if empty["state"] != "no_records" {
		t.Fatalf("完全没有数据行时应判为空表：%v", empty)
	}
	emptyTable := object(empty["table"].(map[string]any))
	if emptyTable["empty"] != true || emptyTable["empty_marker_kind"] != "no_data_rows" || emptyTable["marker_missing"] != true {
		t.Fatalf("判空依据必须如实标出：%v", emptyTable)
	}
}

// 空表里认不出复选框列（没有行可以比对）：多出来的空表头列如实保留，
// Go 侧不得因此拒收一张确实为空的表。
func TestReimburseKeepsEmptyHeaderColumnOnEmptyTable(t *testing.T) {
	reply := reimburseScript(t, `
const doc = frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ id: "gridWF_YB6_110", checkbox: true, headers: reimbursementHeaders, rows: [] }),
  el("div", { class: "ui-jqgrid-emptytext" }, [], "没有数据"),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "no_records" {
		t.Fatalf("带复选框列的空表仍应报 no_records：%v", body)
	}
	table := object(body["table"].(map[string]any))
	if len(table["columns"].([]any)) != 14 || table["empty"] != true {
		t.Fatalf("空表头列要如实保留：%v", table)
	}
	if extra, _ := table["extra_columns"].([]any); len(extra) != 1 || extra[0] != "" {
		t.Fatalf("多出来的空表头列要记在 extra_columns：%v", table)
	}
}

func TestReimburseReportsStructureAndColumnFailures(t *testing.T) {
	for _, test := range []struct {
		name   string
		build  string
		state  string
		reason string
	}{
		{"缺列", `frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ headers: reimbursementHeaders.filter(label => label !== "状态"), rows: [] }),
  el("div", { class: "ui-jqgrid-emptytext" }, [], "没有数据"),
])`, "columns_unverified", ""},
		{"列数对不上", `frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ headers: reimbursementHeaders, rows: [["只有一格"]] }),
])`, "structure_unverified", "cell_count_mismatch"},
		{"没有表格", `frameDoc("/WF_YB6/main2.jsp", [el("div", {}, [], "空页面")])`, "table_not_found", ""},
		{"只有布局表", `frameDoc("/WF_YB6/main2.jsp", [
  layoutTable(reimbursementHeaders, [[], ["查询条件"], ["起", "止", "状态"]]),
  pager(),
  el("div", { class: "ui-jqgrid-emptytext" }, [], "没有数据"),
])`, "table_not_found", ""},
		{"两套表头", `frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ headers: reimbursementHeaders, rows: [] }),
  jqgrid({ headers: reimbursementHeaders, rows: [] }),
  el("div", { class: "ui-jqgrid-emptytext" }, [], "没有数据"),
])`, "structure_unverified", "ambiguous_header_sets"},
		{"只有表头表", `frameDoc("/WF_YB6/main2.jsp", [
  el("table", { class: "ui-jqgrid-htable" }, [
    el("thead", {}, [tr(reimbursementHeaders.map(label => th(label)))]),
  ]),
])`, "structure_unverified", "jqgrid_body_table_missing"},
		{"数据表不唯一", `frameDoc("/WF_YB6/main2.jsp", [
  el("div", { class: "ui-jqgrid-view" }, [
    el("table", { class: "ui-jqgrid-htable" }, [el("thead", {}, [tr(reimbursementHeaders.map(label => th(label)))])]),
    el("table", { class: "ui-jqgrid-btable" }, [el("tbody", {}, [])]),
    el("table", { class: "ui-jqgrid-btable" }, [el("tbody", {}, [])]),
  ]),
])`, "structure_unverified", "ambiguous_body_tables"},
		{"主表空而冻结表有数据", `frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ headers: reimbursementHeaders, rows: [], frozen: [[
    "BX-2026-0001", "测试大类", "P-001", "2026-01-02", "测试摘要", "1200.00", "已审核",
    "测试人甲", "2026-01-05", "09:00", "测试窗口", "已打印", "测试类型",
  ]] }),
])`, "structure_unverified", "frozen_columns_unverified"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := reimburseScript(t, `
const doc = `+test.build+`;
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
			assertReimburseReadOnly(t, reply)
			body := object(reply["reply"].(map[string]any))
			if body["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, body)
			}
			if test.reason != "" && body["reason"] != test.reason {
				t.Fatalf("want reason %q, got %v", test.reason, body)
			}
			if _, leaked := body["table"]; leaked {
				t.Fatalf("失败状态不得带表格数据：%v", body)
			}
		})
	}
}

// 声明过的列在页面上被隐藏时不算失败：如实记进 skipped_columns，其余列照常输出。
func TestReimburseKeepsDeclaredButHiddenColumnInSkipped(t *testing.T) {
	reply := reimburseScript(t, `
const doc = frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({
    headers: reimbursementHeaders.map(label => label === "状态" ? { label, attrs: { style: "display:none" } } : label),
    rows: [["BX-2026-0001", "测试大类", "P-001", "2026-01-02", "测试摘要", "1200.00", "已审核", "测试人甲", "2026-01-05", "09:00", "测试窗口", "已打印", "测试类型"]],
  }),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "ok" {
		t.Fatalf("隐藏列不该让命令失败：%v", body)
	}
	table := object(body["table"].(map[string]any))
	skipped := table["skipped_columns"].([]any)
	if len(skipped) != 1 {
		t.Fatalf("被隐藏的列要记进 skipped_columns：%v", skipped)
	}
	entry := object(skipped[0].(map[string]any))
	if entry["label"] != "状态" || entry["kind"] != "hidden" {
		t.Fatalf("被隐藏的列要标明标签与原因：%v", entry)
	}
	columns := table["columns"].([]any)
	if len(columns) != 12 {
		t.Fatalf("其余 12 列都要有：%v", columns)
	}
	for _, raw := range columns {
		if object(raw.(map[string]any))["label"] == "状态" {
			t.Fatalf("被隐藏的列不得出现在 columns 里：%v", columns)
		}
	}
	row := object(table["rows"].([]any)[0].(map[string]any))
	if row["bill_no"] != "BX-2026-0001" || row["print_flag"] != "已打印" || len(row) != 12 {
		t.Fatalf("行数据按可见列对齐：%v", row)
	}
}

// 表头表（ui-jqgrid-htable）与数据表（ui-jqgrid-btable）分开时也要能按索引对齐。
func TestReimburseReadsSplitHeaderAndBodyTables(t *testing.T) {
	reply := reimburseScript(t, `
const doc = frameDoc("/WF_CWBS/main2.jsp", [
  layoutTable(projectHeaders, [[], ["查询条件"], ["起", "止", "状态"]]),
  pager(),
  jqgrid({ headers: projectHeaders, rows: projectRows }),
]);
installPlatform({ WF_CWBS: { src: "/WF_CWBS/main2.jsp", doc } });
input.command = "projects";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "ok" {
		t.Fatalf("分开的表头表与数据表也要能读：%v", body)
	}
	table := object(body["table"].(map[string]any))
	row := object(table["rows"].([]any)[0].(map[string]any))
	if row["project_code"] != "X-001" || row["available_balance"] != "1500.00" || row["remark"] != "测试备注" {
		t.Fatalf("行数据必须按列对齐：%v", row)
	}
}

// 冻结列会让同一个表头文字出现两次：只保留第一次出现的那一列，其余记下来。
// 隐藏列不出值，但索引照旧对齐，后面的列不许错位。
func TestReimburseDropsDuplicateAndHiddenColumns(t *testing.T) {
	reply := reimburseScript(t, `
const headers = [
  ...reimbursementHeaders,
  { label: "内部编号", attrs: { style: "display:none" } },
  { label: "隐藏二", attrs: { hidden: "" } },
  { label: "隐藏三", attrs: { offsetParent: null } },
  "报销单号",
];
const rows = [[
  ...reimbursementRows[0],
  "HIDDEN-A", "HIDDEN-B", "HIDDEN-C", "BX-2026-0001-DUP",
]];
const doc = frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ id: "gridWF_YB6_110", headers, rows }),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "ok" {
		t.Fatalf("重复列与隐藏列不该让整张表读不出来：%v", body)
	}
	table := object(body["table"].(map[string]any))
	columns := table["columns"].([]any)
	if len(columns) != 13 {
		t.Fatalf("重复列与隐藏列都不出值：%v", columns)
	}
	if last := object(columns[12].(map[string]any)); last["field"] != "business_type" || last["index"] != float64(12) {
		t.Fatalf("索引必须按表头位置对齐：%v", last)
	}
	row := object(table["rows"].([]any)[0].(map[string]any))
	if len(row) != 13 || row["bill_no"] != "BX-2026-0001" || row["business_type"] != "测试类型" {
		t.Fatalf("只取第一次出现的那一列，且不许错位：%v", row)
	}
	skipped := table["skipped_columns"].([]any)
	if len(skipped) != 3 {
		t.Fatalf("隐藏列要记下来：%v", table)
	}
	for position, want := range []float64{13, 14, 15} {
		entry := object(skipped[position].(map[string]any))
		if entry["kind"] != "hidden" || entry["index"] != want {
			t.Fatalf("隐藏列的索引要如实记下：%v", entry)
		}
	}
	dropped := table["dropped_duplicate_columns"].([]any)
	if len(dropped) != 1 {
		t.Fatalf("重复列要记下来：%v", table)
	}
	entry := object(dropped[0].(map[string]any))
	if entry["index"] != float64(16) || entry["label"] != "报销单号" ||
		entry["kind"] != "duplicate" || entry["kept_index"] != float64(0) {
		t.Fatalf("重复列要记下丢掉的位置与保留的位置：%v", entry)
	}
}

// 主表有数据时用主表；冻结表有数据只如实报数，不参与取值。
func TestReimburseUsesMainTableWhenFrozenAlsoHasData(t *testing.T) {
	reply := reimburseScript(t, `
const doc = frameDoc("/WF_CWBS/main2.jsp", [
  jqgrid({ headers: projectHeaders, rows: projectRows, frozen: [projectRows[0].map(() => "冻结列值")] }),
]);
installPlatform({ WF_CWBS: { src: "/WF_CWBS/main2.jsp", doc } });
input.command = "projects";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "ok" {
		t.Fatalf("主表有数据就照常读：%v", body)
	}
	table := object(body["table"].(map[string]any))
	row := object(table["rows"].([]any)[0].(map[string]any))
	if row["project_code"] != "X-001" || row["remark"] != "测试备注" {
		t.Fatalf("取值只能来自主表：%v", row)
	}
	frozen := object(table["frozen_table"].(map[string]any))
	if frozen["tables"] != float64(1) || frozen["rows"] != float64(1) || frozen["non_empty_cells"] != float64(17) {
		t.Fatalf("冻结表的情况要如实报出：%v", table)
	}
}

// 主表与冻结表都空时按空表处理，但必须带页面自己的空标记。
func TestReimburseTreatsBothEmptyTablesAsNoRecords(t *testing.T) {
	reply := reimburseScript(t, `
const doc = frameDoc("/WF_CWBS/main2.jsp", [
  jqgrid({ headers: projectHeaders, rows: [], frozen: [projectHeaders.map(() => "")] }),
  el("div", { class: "ui-jqgrid-emptytext" }, [], "没有数据"),
]);
installPlatform({ WF_CWBS: { src: "/WF_CWBS/main2.jsp", doc } });
input.command = "projects";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "no_records" {
		t.Fatalf("两边都空且页面自己说了没有数据：%v", body)
	}
	table := object(body["table"].(map[string]any))
	if table["empty"] != true || table["empty_marker"] != "没有数据" {
		t.Fatalf("空表必须带页面自己的标记：%v", table)
	}
}

// 框架读不到（跨源）必须明说，不能当成没有数据。
func TestReimburseReportsUnreadableFrame(t *testing.T) {
	reply := reimburseScript(t, `
const node = frame("/WF_YB6/main2.jsp", null);
document = topDoc([node]);
location = document.location;
globalThis.navToPrj = () => {};
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "frame_unreadable" || body["blocked"] != float64(1) {
		t.Fatalf("跨源 iframe 必须报 frame_unreadable：%v", body)
	}
}

func TestReimburseReportsLoginAndEntryFailures(t *testing.T) {
	for _, test := range []struct {
		name      string
		scenario  string
		state     string
		handedOff bool
	}{
		{"认证页", `atLoginReply = true;`, "login_required", true},
		{"别的域名", `document = new Doc("https://auth.seu.edu.cn/dist/", el("body", {}, []));
location = document.location;
globalThis.onOpen = () => {};`, "platform_entry_unverified", false},
		{"没有菜单函数", `installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc: frameDoc("/WF_YB6/main2.jsp", []) } });
delete globalThis.navToPrj;`, "menu_function_missing", false},
		{"读到一半被踢回登录页", `installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc: frameDoc("/WF_YB6/main2.jsp", []) } });
atLoginReply = true;
globalThis.navToPrj = () => {
  document = new Doc("https://auth.seu.edu.cn/dist/", el("body", {}, []));
  location = document.location;
};`, "login_required", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := reimburseScript(t, `
lookupReply = { task, newSpace: true };
`+test.scenario+`
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes, handedOff }));
`)
			assertReimburseReadOnly(t, reply)
			body := object(reply["reply"].(map[string]any))
			if body["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, body)
			}
			if (reply["handedOff"] == float64(1)) != test.handedOff {
				t.Fatalf("hand-off mismatch for %q: %v", test.state, reply)
			}
		})
	}
}

// 菜单项不是可直接读取的地址时，绝不调用它的处理脚本。
func TestReimburseRefusesMenuTargetsItCannotRead(t *testing.T) {
	for _, test := range []struct {
		name   string
		href   string
		state  string
		reason string
	}{
		{"javascript 地址", "javascript:doOpen('x')", "menu_target_unverified", "href_not_a_url"},
		{"空地址", "", "menu_target_unverified", "href_empty"},
		{"跨源地址", "https://example.invalid/a.jsp", "menu_target_unverified", "cross_origin"},
		{"不是 jsp", "/WF_YB6/list.do", "menu_target_unverified", "not_a_jsp_page"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reply := reimburseScript(t, `
const doc = frameDoc("/WF_YB6/main2.jsp", [anchor("历史报销单", `+strconv.Quote(test.href)+`)]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });
input.history = true;
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
			assertReimburseReadOnly(t, reply)
			body := object(reply["reply"].(map[string]any))
			if body["state"] != test.state || body["reason"] != test.reason {
				t.Fatalf("want %s/%s, got %v", test.state, test.reason, body)
			}
		})
	}
}

// 历史报销单：菜单项地址可读时，只把它交给 iframe，再按结构核验读表。
func TestReimburseFollowsHistoryMenuTarget(t *testing.T) {
	reply := reimburseScript(t, `
const menuDoc = frameDoc("/WF_YB6/main2.jsp", [anchor("历史报销单", "/WF_YB6/history.jsp?type=1")]);
const historyDoc = frameDoc("/WF_YB6/history.jsp", [
  jqgrid({ headers: ["报销单号", "总金额"], rows: [["BX-2025-0001", "88.00"]] }),
]);
globalThis.frameDocs = { "https://caiwuchujf.seu.edu.cn/WF_YB6/history.jsp?type=1": historyDoc };
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc: menuDoc } });
input.history = true;
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "ok" || body["view"] != "reimbursements_history" {
		t.Fatalf("历史报销单应当能读：%v", body)
	}
	table := object(body["table"].(map[string]any))
	if table["columns_source"] != "page_headers_unverified" {
		t.Fatalf("历史页的列名未实测：%v", table)
	}
	columns := table["columns"].([]any)
	if object(columns[0].(map[string]any))["field"] != "col_0" ||
		object(columns[1].(map[string]any))["field"] != "col_1" {
		t.Fatalf("未实测的列按列序生成字段名：%v", columns)
	}
	frame := object(body["frame"].(map[string]any))
	menu := object(frame["menu"].(map[string]any))
	if frame["path"] != "/WF_YB6/history.jsp" || menu["label"] != "历史报销单" ||
		len(menu["query_keys"].([]any)) != 1 || menu["query_keys"].([]any)[0] != "type" {
		t.Fatalf("菜单目标要如实记录：%v", frame)
	}
}

func TestReimburseRemunerationReportsMissingMenuItem(t *testing.T) {
	reply := reimburseScript(t, `
const doc = frameDoc("/YBX/main2.jsp", [anchor("别的菜单", "/YBX/other.jsp")]);
installPlatform({ YBX: { src: "/YBX/main2.jsp", doc } });
input.command = "remuneration";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "menu_item_not_found" || body["label"] != "fpffcj_分批发放酬金查询" {
		t.Fatalf("菜单项不存在必须明说：%v", body)
	}
}

// 菜单地址不在属性里时：先体检平台自己的菜单函数，像纯导航才调用，然后按「任意 frame」读表格。
func TestReimburseFollowsVerifiedPlatformMenuHandler(t *testing.T) {
	reply := reimburseScript(t, `
const menuDoc = frameDoc("/YBX/main2.jsp", [
  el("li", {}, [el("a", {
    href: "javascript:void(0)",
    onclick: "if(typeof(globalMenuEvent) == 'function'){var result = eval('globalMenuEvent')('fpffcj_分批发放酬金查询','518','BX-填写报销单');if(!result){return;}};if(typeof(customMenuEvent_10970) == 'function'){var result = eval('customMenuEvent_10970()');}",
  }, [], "fpffcj_分批发放酬金查询")], ""),
]);
const gridDoc = frameDoc("/YBX/fpffcj/main2.jsp", [
  jqgrid({ headers: ["发放批次", "金额"], rows: [["2026-01", "500.00"]] }),
]);
const nodes = installPlatform({ YBX: { src: "/YBX/main2.jsp", doc: menuDoc } });
let called = 0;
menuDoc.defaultView = {
  globalMenuEvent: function (label, id, path) {
    called++;
    nodes.YBX._document = gridDoc;
    return true;
  },
};
input.command = "remuneration";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes, called }));
`)
	assertReimburseReadOnly(t, reply)
	if reply["called"] != float64(1) {
		t.Fatalf("体检通过后应恰好调用一次菜单函数：%v", reply)
	}
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "ok" {
		t.Fatalf("体检通过后应读到表格：%v", body)
	}
	table := object(body["table"].(map[string]any))
	if table["columns_source"] != "page_headers_unverified" {
		t.Fatalf("未实测的页面必须按列序生成字段：%v", table)
	}
	columns := table["columns"].([]any)
	if len(columns) != 2 {
		t.Fatalf("两列都要有：%v", columns)
	}
	if field := object(columns[0].(map[string]any))["field"]; field != "col_0" {
		t.Fatalf("字段名必须按列序生成：%v", columns)
	}
	row := object(table["rows"].([]any)[0].(map[string]any))
	if row["col_0"] != "2026-01" || row["col_1"] != "500.00" {
		t.Fatalf("行数据按列对齐：%v", row)
	}
	frame := object(body["frame"].(map[string]any))
	if frame["path"] != "/YBX/fpffcj/main2.jsp" {
		t.Fatalf("要报出实际读到的 frame：%v", frame)
	}
	menu := object(frame["menu"].(map[string]any))
	if menu["handler"] != "globalMenuEvent" || menu["label"] != "fpffcj_分批发放酬金查询" {
		t.Fatalf("要如实报出走了哪条菜单：%v", menu)
	}
}

// 菜单函数看起来会发请求或改数据时：只报未核验，绝不调用。
func TestReimburseRefusesUnverifiedPlatformMenuHandler(t *testing.T) {
	reply := reimburseScript(t, `
const menuDoc = frameDoc("/YBX/main2.jsp", [
  el("li", {}, [el("a", {
    href: "javascript:void(0)",
    onclick: "if(typeof(globalMenuEvent) == 'function'){var result = eval('globalMenuEvent')('fpffcj_分批发放酬金查询','518','BX-填写报销单');if(!result){return;}};if(typeof(customMenuEvent_10970) == 'function'){var result = eval('customMenuEvent_10970()');}",
  }, [], "fpffcj_分批发放酬金查询")], ""),
]);
installPlatform({ YBX: { src: "/YBX/main2.jsp", doc: menuDoc } });
let called = 0;
menuDoc.defaultView = {
  globalMenuEvent: function () {
    called++;
    $.ajax({ url: "/x" });
    return true;
  },
};
input.command = "remuneration";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes, called }));
`)
	assertReimburseReadOnly(t, reply)
	if reply["called"] != float64(0) {
		t.Fatalf("体检不通过时不得调用菜单函数：%v", reply)
	}
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "menu_handler_unverified" || body["name"] != "globalMenuEvent" {
		t.Fatalf("要明说菜单函数未通过体检：%v", body)
	}
	markers, ok := body["markers"].([]any)
	if !ok || len(markers) == 0 {
		t.Fatalf("要列出命中的标记：%v", body)
	}
	found := false
	for _, raw := range markers {
		if raw == "ajax" {
			found = true
		}
	}
	if !found {
		t.Fatalf("命中的标记要如实列出：%v", markers)
	}
}

// 菜单项指向的处理函数在 frame 里不存在时：如实报缺失，不猜别的路子。
func TestReimburseReportsMissingPlatformMenuHandler(t *testing.T) {
	reply := reimburseScript(t, `
const menuDoc = frameDoc("/YBX/main2.jsp", [
  el("li", {}, [el("a", {
    href: "javascript:void(0)",
    onclick: "if(typeof(globalMenuEvent) == 'function'){var result = eval('globalMenuEvent')('fpffcj_分批发放酬金查询','518','BX-填写报销单');if(!result){return;}};if(typeof(customMenuEvent_10970) == 'function'){var result = eval('customMenuEvent_10970()');}",
  }, [], "fpffcj_分批发放酬金查询")], ""),
]);
installPlatform({ YBX: { src: "/YBX/main2.jsp", doc: menuDoc } });
input.command = "remuneration";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "menu_handler_missing" || body["name"] != "globalMenuEvent" {
		t.Fatalf("要明说菜单函数不存在：%v", body)
	}
}

// 酬金页需要额外选择才出数据时，如实报 unverified，不硬造。
func TestReimburseRemunerationReportsUnverifiedPage(t *testing.T) {
	reply := reimburseScript(t, `
const menuDoc = frameDoc("/YBX/main2.jsp", [anchor("fpffcj_分批发放酬金查询", "/YBX/fpffcj.jsp")]);
const targetDoc = frameDoc("/YBX/fpffcj.jsp", [el("div", {}, [], "请先选择发放计划")]);
globalThis.frameDocs = { "https://caiwuchujf.seu.edu.cn/YBX/fpffcj.jsp": targetDoc };
installPlatform({ YBX: { src: "/YBX/main2.jsp", doc: menuDoc } });
input.command = "remuneration";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "table_not_found" {
		t.Fatalf("没有表格的酬金页必须报出来：%v", body)
	}
}

// 切换下拉要发送表单数据：只读边界内不做，如实报 unverified。
func TestReimburseProjectsRefusesToSwitchFunction(t *testing.T) {
	reply := reimburseScript(t, `
const select = el("select", { id: "formWF_CWBS_5861_d-funcno", selectedIndex: 0 }, [
  el("option", {}, [], "经费负责人查询"),
  el("option", {}, [], "经费负责人院系/部处公用项目查询"),
]);
const year = el("select", { id: "formWF_CWBS_5861_d-year", selectedIndex: 0 }, [
  el("option", {}, [], "2026"),
]);
const doc = frameDoc("/WF_CWBS/main2.jsp", [
  select, year, jqgrid({ headers: projectHeaders, rows: projectRows }),
]);
installPlatform({ WF_CWBS: { src: "/WF_CWBS/main2.jsp", doc } });
input.command = "projects";
input["function"] = "经费负责人院系/部处公用项目查询";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, reply)
	body := object(reply["reply"].(map[string]any))
	if body["state"] != "unverified" || body["reason"] != "switch_requires_form_data" ||
		body["selected"] != "经费负责人查询" {
		t.Fatalf("切换下拉必须报 unverified：%v", body)
	}
	if options, _ := body["options"].([]any); len(options) != 2 {
		t.Fatalf("可选值要如实列出：%v", body)
	}

	// 要求的正是当前所选项时照常读表，并报出下拉的可选值。
	same := reimburseScript(t, `
const select = el("select", { id: "formWF_CWBS_5861_d-funcno", selectedIndex: 0 }, [
  el("option", {}, [], "经费负责人查询"),
  el("option", {}, [], "经费负责人院系/部处公用项目查询"),
]);
const year = el("select", { id: "formWF_CWBS_5861_d-year", selectedIndex: 0 }, [el("option", {}, [], "2026")]);
const doc = frameDoc("/WF_CWBS/main2.jsp", [
  select, year, jqgrid({ headers: projectHeaders, rows: projectRows }),
]);
installPlatform({ WF_CWBS: { src: "/WF_CWBS/main2.jsp", doc } });
input.command = "projects";
input["function"] = "经费负责人查询";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
	assertReimburseReadOnly(t, same)
	body = object(same["reply"].(map[string]any))
	if body["state"] != "ok" {
		t.Fatalf("所选项一致时照常读表：%v", body)
	}
	controls := object(body["controls"].(map[string]any))
	function := object(controls["function"].(map[string]any))
	if function["selected"] != "经费负责人查询" || len(function["options"].([]any)) != 2 {
		t.Fatalf("下拉的可选值与当前项要如实报出：%v", controls)
	}
}

func TestReimburseRunUnknownCommand(t *testing.T) {
	reply := reimburseScript(t, `
input.command = "refund";
await run();
console.log(JSON.stringify(emitted.at(-1)));
`)
	if reply["state"] != "unknown_command" {
		t.Fatalf("只有三个只读子命令：%v", reply)
	}
}

// 合成台读出来的应答必须能直接过 Go 侧核验：脚本与核验规则不允许各说各话。
func TestReimburseSyntheticRepliesPassGoVerification(t *testing.T) {
	for _, test := range []struct {
		name     string
		command  string
		scenario string
		args     []string
		status   int
		state    string
	}{
		{"报销单有数据", "reimbursements", `
const doc = frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ id: "gridWF_YB6_110", checkbox: true, headers: reimbursementHeaders, rows: reimbursementRows }),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });`,
			[]string{"finance", "reimbursements"}, 0, "ok"},
		{"报销单为空", "reimbursements", `
const doc = frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ id: "gridWF_YB6_110", checkbox: true, headers: reimbursementHeaders, rows: [] }),
  el("div", { class: "ui-jqgrid-emptytext" }, [], "没有数据"),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });`,
			[]string{"finance", "reimbursements"}, 0, "no_records"},
		{"经费余额", "projects", `
const doc = frameDoc("/WF_CWBS/main2.jsp", [jqgrid({ headers: projectHeaders, rows: projectRows })]);
installPlatform({ WF_CWBS: { src: "/WF_CWBS/main2.jsp", doc } });`,
			[]string{"finance", "projects"}, 0, "ok"},
		{"报销单含重复列与隐藏列", "reimbursements", `
const doc = frameDoc("/WF_YB6/main2.jsp", [
  jqgrid({ id: "gridWF_YB6_110", checkbox: true, rows: [[...reimbursementRows[0], "HIDDEN", "DUP"]], headers: [
    ...reimbursementHeaders,
    { label: "内部编号", attrs: { style: "display:none" } },
    "报销单号",
  ] }),
]);
installPlatform({ WF_YB6: { src: "/WF_YB6/main2.jsp", doc } });`,
			[]string{"finance", "reimbursements"}, 0, "ok"},
		{"酬金菜单项不存在", "remuneration", `
const doc = frameDoc("/YBX/main2.jsp", [anchor("别的菜单", "/YBX/other.jsp")]);
installPlatform({ YBX: { src: "/YBX/main2.jsp", doc } });`,
			[]string{"finance", "remuneration"}, 1, "menu_item_not_found"},
	} {
		t.Run(test.name, func(t *testing.T) {
			script := reimburseScript(t, test.scenario+`
input.command = "`+test.command+`";
lookupReply = { task, newSpace: true };
await run();
console.log(JSON.stringify({ reply: emitted.at(-1), writes }));
`)
			assertReimburseReadOnly(t, script)
			body := object(script["reply"].(map[string]any))
			stubReimburseBrowser(t, mustJSON(t, body))
			reply := readResult(t, test.status, test.args...)
			if reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Go 侧：schema、输入、状态与核验。
// ---------------------------------------------------------------------------

func stubReimburseBrowser(t *testing.T, reply string) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "browser-input")
	installBrowserHook(t, stubSpec{
		Kind:       "browser",
		RecordFile: calls,
		Append:     true,
		Rules: []stubRule{
			{ContainsLine: `"command"`, Reply: reply},
		},
		Default: stubRule{Reply: `{"state":"finished"}`},
	})
	t.Setenv("PATH", bin)
	return calls
}

// 造一份核验得过的应答：列名、字段、行数都可以按需改。
func reimburseReply(t *testing.T, command, view string, rows int) string {
	t.Helper()
	fields := reimburseRequiredFields[command]
	source := "expected_labels"
	if reimbursePositionalViews[view] || fields == nil {
		source = "page_headers_unverified"
		fields = []string{"col_0", "col_1"}
	}
	columns := []object{}
	for index, field := range fields {
		columns = append(columns, object{"field": field, "label": field, "index": index})
	}
	list := []object{}
	for number := 0; number < rows; number++ {
		row := object{}
		for _, field := range fields {
			row[field] = "测试值"
		}
		list = append(list, row)
	}
	table := object{
		"state": "ok", "columns": columns, "columns_source": source,
		"rows": list, "empty": rows == 0, "skipped_columns": []object{}, "extra_columns": []string{},
		"dropped_duplicate_columns": []object{},
		"frozen_table":              object{"tables": 0, "rows": 0, "non_empty_cells": 0},
		"total_records_text":        nil,
	}
	if rows == 0 {
		table["empty_marker"] = "没有数据"
		table["empty_marker_kind"] = "text"
	} else {
		table["empty_marker"] = nil
		table["empty_marker_kind"] = nil
	}
	state := "ok"
	if rows == 0 {
		state = "no_records"
	}
	body := object{
		"state": state, "command": command, "view": view,
		"entry":     "https://caiwuchujf.seu.edu.cn/WFManager/home2.jsp",
		"menu_code": "WF_YB6",
		"frame":     object{"state": "ok", "path": "/WF_YB6/main2.jsp", "query_keys": []string{}, "menu": nil},
		"table":     table, "controls": object{},
		"amount_unit": "unverified", "pagination_semantics": "unverified",
		"notes": []string{"测试备注"}, "space": 8, "new_space": true,
	}
	return mustJSON(t, body)
}

func TestReimburseSchema(t *testing.T) {
	for _, command := range []string{"reimbursements", "remuneration", "projects"} {
		spec := readResult(t, 0, "schema", "finance", command)
		if spec["authentication"] != "browser_session" || spec["effect"] != "read" ||
			!strings.Contains(spec["usage"].(string), "finance "+command) {
			t.Fatalf("unexpected %s schema: %v", command, spec)
		}
		flags := map[string]object{}
		for _, parameter := range spec["parameters"].([]any) {
			flag := object(parameter.(map[string]any))
			flags[flag["name"].(string)] = flag
		}
		if flags["space"]["default"] != nil || flags["resume"]["type"] != "boolean" {
			t.Fatalf("unexpected %s session flags: %v", command, flags)
		}
		switch command {
		case "reimbursements":
			if len(flags) != 3 || flags["history"]["type"] != "boolean" || flags["history"]["default"] != false {
				t.Fatalf("unexpected reimbursements flags: %v", flags)
			}
		case "remuneration":
			if len(flags) != 2 {
				t.Fatalf("unexpected remuneration flags: %v", flags)
			}
		case "projects":
			if len(flags) != 4 || flags["function"]["default"] != "" || flags["year"]["default"] != "" {
				t.Fatalf("unexpected projects flags: %v", flags)
			}
		}
	}
}

func TestReimburseBrowserInput(t *testing.T) {
	for _, test := range []struct {
		name  string
		args  []string
		input string
	}{
		{"reimbursements", []string{"finance", "reimbursements"},
			`{"command":"reimbursements","history":false,"resume":false,"space":null}`},
		{"history with space", []string{"finance", "reimbursements", "--history", "--space", "8", "--resume"},
			`{"command":"reimbursements","history":true,"resume":true,"space":8}`},
		{"remuneration", []string{"finance", "remuneration"},
			`{"command":"remuneration","history":false,"resume":false,"space":null}`},
		{"projects", []string{"finance", "projects", "--function", "经费负责人查询", "--year", "2026"},
			`{"command":"projects","function":"经费负责人查询","history":false,"resume":false,"space":null,"year":"2026"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubReimburseBrowser(t, reimburseReply(t, "reimbursements", "reimbursements", 1))
			if reply := readResult(t, 0, test.args...); reply["state"] != "ok" {
				t.Fatal(reply)
			}
			got, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if want := "const input = " + test.input; !strings.HasPrefix(string(got), want) {
				t.Fatalf("browser input = %q, want prefix %q", got, want)
			}
			// 输入里绝不带任何凭据。
			for _, forbidden := range []string{"password", "passwd", "secret", "credential", "口令", "密码"} {
				if strings.Contains(strings.ToLower(string(got)), forbidden) {
					t.Fatalf("browser input leaks %q: %s", forbidden, got)
				}
			}
		})
	}
}

func TestReimburseUsageErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"resume without space", []string{"finance", "reimbursements", "--resume"}, "--space"},
		{"zero space", []string{"finance", "remuneration", "--space", "0"}, "--space"},
		{"negative space", []string{"finance", "projects", "--space=-1"}, "--space"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := stubReimburseBrowser(t, reimburseReply(t, "reimbursements", "reimbursements", 1))
			code, output, stderr := invoke(test.args...)
			if _, err := os.Stat(calls); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("expected no browser call, stat %q returned %v", calls, err)
			}
			if code != 2 || output != "" || !strings.Contains(stderr, test.want) {
				t.Fatalf("expected a usage error, got status %d, stdout %q, stderr %q", code, output, stderr)
			}
		})
	}
}

func TestReimburseFailureStatesPassThrough(t *testing.T) {
	for _, test := range []struct {
		name  string
		reply string
		state string
	}{
		{"login required", `{"state":"login_required","command":"reimbursements","reason":"signon_page","space":8,"new_space":true}`, "login_required"},
		{"entry unverified", `{"state":"platform_entry_unverified","command":"reimbursements","space":8,"new_space":true}`, "platform_entry_unverified"},
		{"menu function missing", `{"state":"menu_function_missing","command":"reimbursements","space":8,"new_space":true}`, "menu_function_missing"},
		{"menu item not found", `{"state":"menu_item_not_found","command":"remuneration","label":"fpffcj_分批发放酬金查询","space":8,"new_space":true}`, "menu_item_not_found"},
		{"menu target unverified", `{"state":"menu_target_unverified","command":"remuneration","reason":"href_not_a_url","space":8,"new_space":true}`, "menu_target_unverified"},
		{"frame unreadable", `{"state":"frame_unreadable","command":"reimbursements","blocked":1,"space":8,"new_space":true}`, "frame_unreadable"},
		{"frame not loaded", `{"state":"frame_not_loaded","command":"reimbursements","space":8,"new_space":true}`, "frame_not_loaded"},
		{"table not found", `{"state":"table_not_found","command":"remuneration","space":8,"new_space":true}`, "table_not_found"},
		{"columns unverified", `{"state":"columns_unverified","command":"reimbursements","space":8,"new_space":true}`, "columns_unverified"},
		{"structure unverified", `{"state":"structure_unverified","command":"reimbursements","reason":"cell_count_mismatch","space":8,"new_space":true}`, "structure_unverified"},
		{"unverified", `{"state":"unverified","command":"projects","reason":"switch_requires_form_data","space":8,"new_space":true}`, "unverified"},
		{"browser error", `{"state":"browser_error","command":"reimbursements","space":8,"new_space":true}`, "browser_error"},
		{"space missing", `{"state":"reimburse_space_missing","space":9}`, "reimburse_space_missing"},
		{"tab ambiguous", `{"state":"reimburse_tab_ambiguous","command":"reimbursements","tabs":2,"space":8,"new_space":true}`, "reimburse_tab_ambiguous"},
		{"unknown command", `{"state":"unknown_command","space":null,"new_space":false}`, "unknown_command"},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubReimburseBrowser(t, test.reply)
			if reply := readResult(t, 1, "finance", "reimbursements"); reply["state"] != test.state {
				t.Fatalf("want %q, got %v", test.state, reply)
			}
		})
	}
}

// 核验通过的状态：只有 ok 退出码 0，no_records 带着核验过的结构但仍是非零。
func TestReimburseNoRecordsIsVerifiedButNotSuccess(t *testing.T) {
	stubReimburseBrowser(t, reimburseReply(t, "reimbursements", "reimbursements", 0))
	reply := readResult(t, 0, "finance", "reimbursements")
	if reply["state"] != "no_records" {
		t.Fatalf("空表要如实报 no_records：%v", reply)
	}
	table := object(reply["table"].(map[string]any))
	if table["empty"] != true || table["empty_marker"] != "没有数据" {
		t.Fatalf("空表必须带页面自己的标记：%v", table)
	}
	if reply["space"] != nil {
		t.Fatalf("本次新建的空间要收掉：%v", reply)
	}
}

func TestReimburseHistoryAndRemunerationArePositional(t *testing.T) {
	stubReimburseBrowser(t, reimburseReply(t, "reimbursements", "reimbursements_history", 1))
	reply := readResult(t, 0, "finance", "reimbursements", "--history")
	table := object(reply["table"].(map[string]any))
	if table["columns_source"] != "page_headers_unverified" {
		t.Fatalf("历史报销单的列名未实测：%v", table)
	}
	stubReimburseBrowser(t, reimburseReply(t, "remuneration", "remuneration", 0))
	empty := readResult(t, 0, "finance", "remuneration")
	if empty["state"] != "no_records" {
		t.Fatalf("酬金空表：%v", empty)
	}
}

// 声称成功就必须真的带着核验过的结构；空表没声明 empty 一律拒收。
func TestReimburseRejectsUnverifiableSuccess(t *testing.T) {
	ok := reimburseReply(t, "reimbursements", "reimbursements", 2)
	empty := reimburseReply(t, "reimbursements", "reimbursements", 0)
	for _, test := range []struct {
		name  string
		reply string
	}{
		{"空表没有 empty 标记", strings.Replace(empty, `"empty_marker":"没有数据"`, `"empty_marker":""`, 1)},
		{"空表没声明 empty", strings.Replace(empty, `"empty":true`, `"empty":false`, 1)},
		{"有行却声明为空", strings.Replace(ok, `"empty":false`, `"empty":true`, 1)},
		{"缺列", strings.Replace(ok, `{"field":"bill_no","index":0,"label":"bill_no"},`, ``, 1)},
		{"缺必需字段", strings.Replace(ok, `"field":"status"`, `"field":"status_x"`, 1)},
		{"行少一列", strings.Replace(ok, `"status":"测试值",`, ``, 1)},
		{"行多一列", strings.Replace(ok, `"bill_no":"测试值"`, `"bill_no":"测试值","surprise":"x"`, 1)},
		{"行值不是字符串", strings.Replace(ok, `"bill_no":"测试值"`, `"bill_no":7`, 1)},
		{"列来源不对", strings.Replace(ok, `"columns_source":"expected_labels"`, `"columns_source":"page_headers_unverified"`, 1)},
		{"未实测的语义被填了值", strings.Replace(ok, `"amount_unit":"unverified"`, `"amount_unit":"yuan"`, 1)},
		{"分页语义被填了值", strings.Replace(ok, `"pagination_semantics":"unverified"`, `"pagination_semantics":"page"`, 1)},
		{"没有备注", strings.Replace(ok, `"notes":["测试备注"]`, `"notes":[]`, 1)},
		{"视图与命令不符", strings.Replace(ok, `"view":"reimbursements"`, `"view":"projects"`, 1)},
		{"未知命令", strings.Replace(ok, `"command":"reimbursements"`, `"command":"refund"`, 1)},
		{"历史视图冒充核验过列名", strings.Replace(ok, `"view":"reimbursements"`, `"view":"reimbursements_history"`, 1)},
		{"列索引重复", strings.Replace(ok, `{"field":"bill_no","index":0,`, `{"field":"bill_no","index":1,`, 1)},
		{"列索引不是整数", strings.Replace(ok, `"index":0`, `"index":0.5`, 1)},
		{"列索引是负数", strings.Replace(ok, `"index":0`, `"index":-1`, 1)},
		{"跳过的列又出现在列里", strings.Replace(ok, `"skipped_columns":[]`, `"skipped_columns":[{"index":0,"kind":"hidden"}]`, 1)},
		{"丢弃的重复列又出现在列里", strings.Replace(ok, `"dropped_duplicate_columns":[]`, `"dropped_duplicate_columns":[{"index":0,"kind":"duplicate"}]`, 1)},
		{"跳过的列没有种类", strings.Replace(ok, `"skipped_columns":[]`, `"skipped_columns":[{"index":0}]`, 1)},
		{"冻结表计数不是数字", strings.Replace(ok, `"non_empty_cells":0`, `"non_empty_cells":"x"`, 1)},
		{"冻结表计数是负数", strings.Replace(ok, `"tables":0`, `"tables":-1`, 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			stubReimburseBrowser(t, test.reply)
			reply := readResult(t, 1, "finance", "reimbursements")
			if reply["state"] != "error" || !strings.Contains(reply["message"].(string), "无法核验") {
				t.Fatalf("an unverifiable success must be refused: %v", reply)
			}
		})
	}
}

// 复用别人的空间时不能收掉它。
func TestReimburseKeepsReusedSpace(t *testing.T) {
	calls := stubReimburseBrowser(t, strings.Replace(
		reimburseReply(t, "projects", "projects", 1), `"new_space":true`, `"new_space":false`, 1))
	reply := readResult(t, 0, "finance", "projects")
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

// 新建的空间在核验通过后要收掉。
func TestReimburseFinishesNewSpace(t *testing.T) {
	calls := stubReimburseBrowser(t, reimburseReply(t, "projects", "projects", 1))
	reply := readResult(t, 0, "finance", "projects")
	if reply["state"] != "ok" || reply["space"] != nil {
		t.Fatalf("a freshly created space must be cleaned up: %v", reply)
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `{"space":8}`) {
		t.Fatalf("the new space must be finished: %q", got)
	}
}

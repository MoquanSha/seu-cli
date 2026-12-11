// 财务处综合信息平台（上海复翼）报销、酬金与经费余额只读查询。
// 这个系统是老式 JSP + jqGrid：没有 JSON 接口，数据在同源 iframe 的 DOM 里。
// 本脚本只做两件事：切换平台自己的菜单、读 iframe 里的表格。
// 硬性边界：不点击任何按钮、不填写任何输入框、不发送任何表单数据、不下载任何附件。
// 顶层框架页上常驻的那个表单（含若干输入框与按钮）一律不碰、不填、不点。

const reimburseSpace = "东南大学财务处综合信息查询";
const reimburseOrigin = "https://caiwuchujf.seu.edu.cn";
const reimburseEntryPath = "/WFManager/home2.jsp";
const reimburseEntry = reimburseOrigin + reimburseEntryPath;
// 平台顶层框架页用它切菜单；本脚本只调用它，不自己拼地址、不自己发请求。
const reimburseMenuFunction = "navToPrj";
const reimbursePollMs = 300;
const reimburseWaitMs = 20000;

// 允许出现的菜单 code 与它们各自加载的框架页地址。
const reimburseViews = Object.freeze({
  reimbursements: {
    code: "WF_YB6",
    frame_path: "/WF_YB6/main2.jsp",
    menu_label: null,
    function_select: null,
    year_select: null,
    columns: [
      ["报销单号", "bill_no"],
      ["业务大类", "business_category"],
      ["项目号", "project_no"],
      ["填写日期", "filled_on"],
      ["摘要", "summary"],
      ["总金额", "total_amount"],
      ["状态", "status"],
      ["实际报销人", "actual_reimburser"],
      ["预约日期", "appointment_date"],
      ["预约时间", "appointment_time"],
      ["预约窗口", "appointment_window"],
      ["打印标识", "print_flag"],
      ["业务类型", "business_type"],
    ],
  },
  reimbursements_history: {
    code: "WF_YB6",
    frame_path: "/WF_YB6/main2.jsp",
    menu_label: "历史报销单",
    function_select: null,
    year_select: null,
    columns: null,
  },
  remuneration: {
    code: "YBX",
    frame_path: "/YBX/main2.jsp",
    menu_label: "fpffcj_分批发放酬金查询",
    function_select: null,
    year_select: null,
    columns: null,
  },
  projects: {
    code: "WF_CWBS",
    frame_path: "/WF_CWBS/main2.jsp",
    menu_label: null,
    function_select: "formWF_CWBS_5861_d-funcno",
    year_select: "formWF_CWBS_5861_d-year",
    columns: [
      ["项目代码", "project_code"],
      ["项目名称", "project_name"],
      ["负责人", "owner"],
      ["年初数", "opening_balance"],
      ["本年收入/预算", "annual_income_budget"],
      ["本年支出", "annual_expense"],
      ["本年调整", "annual_adjustment"],
      ["预算执行率", "budget_execution_rate"],
      ["项目余额", "project_balance"],
      ["冻结数", "frozen_amount"],
      ["可用余额", "available_balance"],
      ["执行比例（%）", "execution_ratio_percent"],
      ["执行数占比（%）", "execution_share_percent"],
      ["创建时间", "created_at"],
      ["操作", "operation"],
      ["实际可用数", "actual_available"],
      ["备注", "remark"],
    ],
  },
});

// 顶层框架页上常驻的表单一律不碰。
const reimburseSleep = () => new Promise(resolve => setTimeout(resolve, reimbursePollMs));

function reimburseNotes(view) {
  const notes = [
    "只读：只切换平台菜单并读表格，不点击任何按钮，不填写任何输入框，不发送任何表单数据。",
    "金额列按页面原值输出，单位未实测（可能是元），未做任何换算。",
    "只读当前页：没有操作分页控件，分页语义未实测。",
    "状态列的取值范围未实测：按页面原值输出。",
  ];
  if (view === "reimbursements") {
    notes.push("「报销单管理」是 WF_YB6 框架页的缺省表格，列名来自页面探查；是否需要先选角色未实测。");
    notes.push("报销单号、摘要、实际报销人等列可能含个人信息：按页面原值输出，不做脱敏。");
  }
  if (view === "reimbursements_history") {
    notes.push("「历史报销单」的表格列从未实测：只做结构核验，字段名按列序生成（col_<列序>）。");
  }
  if (view === "remuneration") {
    notes.push("「fpffcj_分批发放酬金查询」的表格列、是否需要先选年度或发放计划均未实测：只做结构核验，字段名按列序生成。");
    notes.push("若菜单项的地址不是可直接读取的 URL（href 为 javascript: 或为空），本命令不会调用它的处理脚本，直接报 unverified。");
  }
  if (view === "projects") {
    notes.push("默认读「经费负责人查询」；--function 与 --year 只用于核对当前所选项，不切换（切换要发送表单数据，超出只读边界）。");
    notes.push("是否含子项目、是否含零余额等筛选项同样只读不切换。");
  }
  return notes;
}

// 顶层框架页的现状：只看地址与菜单函数在不在，不看任何表单。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function reimburseTopView(args) {
  const originOk = location.origin === args.origin;
  let menuFunction = false;
  try { menuFunction = typeof globalThis[args.menuFunction] === "function"; } catch { menuFunction = false; }
  let frames = 0;
  try { frames = document.querySelectorAll("iframe").length; } catch { frames = 0; }
  return { origin_ok: originOk, path: location.pathname, href_origin: location.origin, menu_function: menuFunction, frames };
}

// 调用平台自己的菜单函数切菜单。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function reimburseMenuSwitch(args) {
  let fn = null;
  try { fn = typeof globalThis[args.menuFunction] === "function" ? globalThis[args.menuFunction] : null; } catch { fn = null; }
  if (!fn) return { state: "menu_function_missing", name: args.menuFunction };
  try { fn(args.code); } catch { return { state: "menu_switch_failed", reason: "exception" }; }
  return { state: "ok", code: args.code };
}

// 在目标 frame 里找文字完全等于 label 的菜单链接，只读它的地址。
// 地址不是可直接读取的 URL 时一律不调用任何处理脚本，报 unverified。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function reimburseMenuTarget(args) {
  const readText = node => {
    let text = "";
    try { text = node.textContent ?? ""; } catch { text = ""; }
    return String(text).replace(/\s+/g, " ").trim();
  };
  let frames = [];
  try { frames = [...document.querySelectorAll("iframe")]; } catch { return { state: "frame_not_loaded", reason: "top_unreadable" }; }
  let doc = null;
  for (const frame of frames) {
    let inner = null;
    try { inner = frame.contentDocument; } catch { inner = null; }
    if (!inner) continue;
    let path = "";
    try { path = inner.location ? inner.location.pathname : ""; } catch { path = ""; }
    if (path === args.framePath) { doc = inner; break; }
  }
  if (!doc) return { state: "frame_not_loaded", frame_path: args.framePath };
  // 菜单项不一定是 <a>：平台里也有按钮和列表项。按选择器优先级取第一个「恰好命中一个」的。
  const selectors = ["a", "button", "input[type=button]", "input[type=submit]", "li", "span"];
  const labelOf = node => {
    const text = readText(node);
    if (text) return text;
    let raw = "";
    try { raw = String(node.getAttribute("value") ?? ""); } catch { raw = ""; }
    return raw.replace(/\s+/g, " ").trim();
  };
  let found = [];
  let scanned = 0;
  for (const selector of selectors) {
    let nodes = [];
    try { nodes = [...doc.querySelectorAll(selector)]; } catch { nodes = []; }
    scanned += nodes.length;
    const hits = nodes.filter(node => labelOf(node) === args.label);
    if (hits.length === 1) { found = hits; break; }
    if (hits.length > 1) return { state: "menu_item_ambiguous", label: args.label, matches: hits.length };
  }
  if (!found.length) return { state: "menu_item_not_found", label: args.label, anchors: scanned };
  let href = "";
  try { href = String(found[0].getAttribute("href") ?? ""); } catch { href = ""; }
  let trimmed = href.trim();
  if (trimmed === "" || /^javascript:/i.test(trimmed) || trimmed === "#") {
    // 地址写在处理脚本属性里时，只读那段字符串里的页面地址，不执行它。
    let handler = "";
    try { handler = String(found[0].getAttribute("onclick") ?? ""); } catch { handler = ""; }
    const parts = String(handler).split(/['"]/).map(part => part.trim()).filter(Boolean);
    const candidate = parts.find(part => /\.jsp(\?|$)/i.test(part));
    if (candidate) trimmed = candidate;
  }
  // 地址不在属性里时：看菜单项是不是走平台自己的页面打开接口。只解析参数，不执行。
  const parsePageOpen = raw => {
    const text = String(raw ?? "");
    const name = "openExternal";
    const at = text.indexOf(name);
    if (at < 0) return null;
    const tail = text.slice(at + name.length);
    const open = tail.indexOf("(");
    const close = open >= 0 ? tail.indexOf(")", open) : -1;
    if (close <= open) return null;
    const parsed = (tail.slice(open + 1, close).match(/'([^']*)'|"([^"]*)"/g) ?? []).map(token => token.slice(1, -1));
    if (parsed.length < 3 || !/^[0-9]+$/.test(parsed[1])) return null;
    const node = text.match(/setData\(\s*['"]currMenuNodeId['"]\s*,\s*([0-9]+)\s*\)/);
    return {
      kind: "page_open",
      name: "$.page.realOpenExternal",
      project: parsed[0],
      winno: parsed[1],
      label: parsed[2],
      menu_node_id: node ? node[1] : null,
    };
  };
  // 体检页面打开接口：出现会改数据的字样就拒绝调用；取页面定义与内容属于读取，如实记下。
  const inspectPageOpen = (document, handler) => {
    let view = null;
    try { view = document.defaultView || document.parentWindow || null; } catch { view = null; }
    let jq = null;
    try { jq = view ? view.$ : null; } catch { jq = null; }
    const page = jq ? jq.page : null;
    const open = page ? page.realOpenExternal : null;
    if (typeof open !== "function") return { state: "menu_handler_missing", name: handler.name };
    let source = "";
    try { source = String(open); } catch { source = ""; }
    const markers = ["submit", "save", "delete", "update", "insert", "upload", "download", "form"]
      .filter(word => new RegExp("\\b" + word + "\\b", "i").test(source));
    if (markers.length) return { state: "menu_handler_unverified", name: handler.name, markers };
    const reads = ["ajax", "post", "xhr", "fetch"].filter(word => new RegExp("\\b" + word + "\\b", "i").test(source));
    return { state: "ok", name: handler.name, navigation_requests: reads };
  };
  const parseHandler = raw => {
    const text = String(raw ?? "");
    const name = "globalMenuEvent";
    let from = 0;
    for (;;) {
      const at = text.indexOf(name, from);
      if (at < 0) return null;
      const tail = text.slice(at + name.length);
      const open = tail.indexOf("(");
      const close = open >= 0 ? tail.indexOf(")", open) : -1;
      if (close > open) {
        const group = tail.slice(open + 1, close);
        const parsed = (group.match(/'([^']*)'|"([^"]*)"/g) ?? []).map(token => token.slice(1, -1));
        // 页面真实写法里函数名会出现多次（typeof 判断 + eval 调用），只有带参数的那处才算调用。
        if (parsed.length >= 2) return { name, args: parsed };
      }
      from = at + name.length;
    }
  };
  // 体检：只允许看起来是纯导航的函数，出现可能发请求或改数据的字样就拒绝调用。
  const inspectHandler = (document, name) => {
    let view = null;
    try { view = document.defaultView || document.parentWindow || null; } catch { view = null; }
    let fn = null;
    try { fn = view ? view[name] : null; } catch { fn = null; }
    if (typeof fn !== "function") return { state: "menu_handler_missing", name };
    let source = "";
    try { source = String(fn); } catch { source = ""; }
    const markers = ["submit", "ajax", "post", "xhr", "fetch", "form", "send", "upload", "download", "open"]
      .filter(word => new RegExp("\\b" + word + "\\b", "i").test(source));
    if (markers.length) return { state: "menu_handler_unverified", name, markers };
    return { state: "ok", name, length: source.length };
  };
  let handler = null;
  let handlerCheck = null;
  {
    let raw = "";
    try { raw = String(found[0].getAttribute("onclick") ?? ""); } catch { raw = ""; }
    handler = parsePageOpen(raw);
    if (handler) handlerCheck = inspectPageOpen(doc, handler);
    if (!handler) {
      handler = parseHandler(raw);
      if (handler) handlerCheck = inspectHandler(doc, handler.name);
    }
  }
  if (handler && trimmed !== "" && !/^javascript:/i.test(trimmed) && trimmed !== "#") {
    // 属性里本来就有地址：按地址走，不碰处理脚本。
    handler = null;
    handlerCheck = null;
  }
  if (handler) {
    if (handlerCheck.state !== "ok") return { ...handlerCheck, label: args.label };
    return { state: "ok", label: args.label, handler, handler_check: handlerCheck };
  }
  if (trimmed === "") return { state: "menu_target_unverified", label: args.label, reason: "href_empty" };
  if (/^javascript:/i.test(trimmed)) {
    return { state: "menu_target_unverified", label: args.label, reason: "href_not_a_url", href_kind: "javascript" };
  }
  if (trimmed === "#") return { state: "menu_target_unverified", label: args.label, reason: "href_not_a_url", href_kind: "hash" };
  let url = null;
  try { url = new URL(trimmed, doc.location ? doc.location.href : args.origin); } catch {
    return { state: "menu_target_unverified", label: args.label, reason: "href_unparsable" };
  }
  if (url.origin !== args.origin) {
    return { state: "menu_target_unverified", label: args.label, reason: "cross_origin", href_origin: url.origin };
  }
  if (!/\.jsp$/i.test(url.pathname)) {
    return { state: "menu_target_unverified", label: args.label, reason: "not_a_jsp_page", path: url.pathname };
  }
  return {
    state: "ok",
    label: args.label,
    url: url.href,
    path: url.pathname,
    query_keys: [...new Set([...url.searchParams.keys()])].sort(),
  };
}

// 把承载 framePath 的那个 iframe 指向菜单项的地址：等同于菜单切换，不发送任何数据。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function reimburseFrameNavigate(args) {
  let frames = [];
  try { frames = [...document.querySelectorAll("iframe")]; } catch { return { state: "frame_not_loaded", reason: "top_unreadable" }; }
  for (const frame of frames) {
    let inner = null;
    try { inner = frame.contentDocument; } catch { inner = null; }
    if (!inner) continue;
    let path = "";
    try { path = inner.location ? inner.location.pathname : ""; } catch { path = ""; }
    if (path !== args.framePath) continue;
    frame.src = args.url;
    return { state: "ok", path: args.path };
  }
  return { state: "frame_not_loaded", frame_path: args.framePath };
}

// 体检通过后调用平台自己的菜单函数：只传解析出来的参数，不碰别的处理脚本。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function reimburseMenuInvoke(args) {
  let frames = [];
  try { frames = [...document.querySelectorAll("iframe")]; } catch { return { state: "frame_not_loaded", reason: "top_unreadable" }; }
  for (const frame of frames) {
    let inner = null;
    try { inner = frame.contentDocument; } catch { inner = null; }
    if (!inner) continue;
    let path = "";
    try { path = inner.location ? inner.location.pathname : ""; } catch { path = ""; }
    if (path !== args.framePath) continue;
    let view = null;
    try { view = inner.defaultView || inner.parentWindow || null; } catch { view = null; }
    if (args.handler && args.handler.kind === "page_open") {
      const handler = args.handler;
      let jq = null;
      try { jq = view ? view.$ : null; } catch { jq = null; }
      const page = jq ? jq.page : null;
      const open = page ? page.realOpenExternal : null;
      if (typeof open !== "function") return { state: "menu_handler_missing", name: handler.name };
      try {
        // 平台自己的顺序：先记下当前菜单节点（纯页面状态），再打开页面。
        const context = jq ? jq.userContext : null;
        if (context && typeof context.setData === "function" && handler.menu_node_id) {
          context.setData("currMenuNodeId", Number(handler.menu_node_id));
        }
        // 必须按方法调用：平台实现里用 this 访问页面列表。
        page.realOpenExternal(handler.project, handler.winno, handler.label);
      } catch (error) {
        return { state: "menu_switch_failed", reason: "exception", message: String(error).slice(0, 240) };
      }
      return { state: "ok", name: handler.name };
    }
    let fn = null;
    try { fn = view ? view[args.name] : null; } catch { fn = null; }
    if (typeof fn !== "function") return { state: "menu_handler_missing", name: args.name };
    try { fn.call(view, ...args.args); } catch (error) {
      return { state: "menu_switch_failed", reason: "exception", message: String(error).slice(0, 240) };
    }
    return { state: "ok", name: args.name };
  }
  return { state: "frame_not_loaded", frame_path: args.framePath };
}

// 读目标 frame 里的表格：表头映射成字段名，行数据按列对齐。
// 空表必须带页面自己的空标记，否则一律按结构变了处理。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function reimburseFrameView(args) {
  const readText = node => {
    let text = "";
    try { text = node.textContent ?? ""; } catch { text = ""; }
    return String(text).replace(/\s+/g, " ").trim();
  };
  if (location.origin !== args.origin) return { state: "origin_unverified", href_origin: location.origin };
  let frames = [];
  try { frames = [...document.querySelectorAll("iframe")]; } catch { return { state: "frame_unreadable", reason: "top_unreadable" }; }
  const wanted = args.framePath ?? null;
  // scopePath：只在这个 frame 及其嵌套 frame 里找表（菜单打开的页面属于它自己的 frame 子树）。
  const scopePath = args.scopePath ?? null;
  const anchorPath = wanted ?? scopePath;
  const dir = anchorPath ? anchorPath.slice(0, anchorPath.lastIndexOf("/") + 1) : null;
  // 页面打开后 frame 地址可能变成同项目下的新路径，所以按项目目录匹配而不是整条路径。
  const scopeDir = scopePath ? scopePath.slice(0, scopePath.lastIndexOf("/") + 1) : null;
  const docs = [];
  let blocked = 0;
  let readable = 0;
  for (const frame of frames) {
    let src = "";
    try { src = String(frame.getAttribute("src") ?? ""); } catch { src = ""; }
    let inner = null;
    try { inner = frame.contentDocument; } catch { inner = null; }
    if (!inner) {
      if (dir && src.includes(dir)) blocked++;
      continue;
    }
    readable++;
    let path = "";
    try { path = inner.location ? inner.location.pathname : ""; } catch { path = ""; }
    if (scopeDir !== null) {
      if (!path.startsWith(scopeDir)) continue;
    } else if (wanted !== null && path !== wanted) {
      continue;
    }
    docs.push({ doc: inner, path });
  }
  if (!docs.length) {
    return blocked
      ? { state: "frame_unreadable", frames: frames.length, blocked }
      : { state: "frame_not_loaded", frames: frames.length, readable };
  }
  let picked = docs[0];
  let gridsInScope = 1;
  if (scopePath !== null || wanted === null) {
    // 页面打开之后地址未知：把所有 frame（含嵌套一层）都算进来，必须恰好一个可见的 jqGrid 表头表。
    const nested = [];
    for (const entry of docs) {
      let inner = [];
      try { inner = [...entry.doc.querySelectorAll("iframe")]; } catch { inner = []; }
      for (const frame of inner) {
        let innerDoc = null;
        try { innerDoc = frame.contentDocument; } catch { innerDoc = null; }
        if (!innerDoc) continue;
        let innerPath = "";
        try { innerPath = innerDoc.location ? innerDoc.location.pathname : ""; } catch { innerPath = ""; }
        nested.push({ doc: innerDoc, path: innerPath, nested: true });
      }
    }
    const all = [...docs, ...nested];
    const grids = all.map(entry => {
      let tables = [];
      try { tables = [...entry.doc.querySelectorAll("table")]; } catch { tables = []; }
      const htables = tables.filter(table => String(table.className ?? "").split(/\s+/).includes("ui-jqgrid-htable"));
      const visible = htables.filter(table => {
        try { return table.offsetParent !== null; } catch { return false; }
      });
      return { entry, htables: htables.length, visible: visible.length };
    }).filter(item => item.htables > 0);
    const visibleGrids = grids.filter(item => item.visible > 0);
    gridsInScope = grids.length;
    const pool = visibleGrids.length ? visibleGrids : grids;
    if (!pool.length) {
      return {
        state: "table_not_found",
        frame_path: null,
        frames: frames.length,
        paths: all.map(entry => entry.path).slice(0, 8),
      };
    }
    if (pool.length > 1) {
      return {
        state: "structure_unverified",
        reason: "ambiguous_grids",
        frames: pool.length,
        paths: pool.map(item => item.entry.path).slice(0, 8),
      };
    }
    picked = pool[0].entry;
  }
  const doc = picked.doc;
  const framePath = picked.path;
  let ready = "complete";
  try { ready = doc.readyState ?? "complete"; } catch { ready = "complete"; }
  if (ready !== "complete") return { state: "loading", ready };

  const classTokens = node => {
    let raw = "";
    try { raw = String(node.className ?? ""); } catch { raw = ""; }
    return raw.split(/\s+/).filter(Boolean);
  };
  const hasClass = (node, name) => classTokens(node).includes(name);
  const headerCells = table => {
    let rows = [];
    try { rows = [...table.querySelectorAll("thead tr")]; } catch { rows = []; }
    if (!rows.length) {
      try { rows = [...table.querySelectorAll("tr")]; } catch { rows = []; }
    }
    for (const row of rows) {
      const cells = [...row.children].filter(cell => cell.tagName === "TH");
      if (cells.length) return cells;
    }
    return [];
  };
  const bodyRows = table => {
    let rows = [];
    try { rows = [...table.querySelectorAll("tbody tr")]; } catch { rows = []; }
    if (!rows.length) {
      try { rows = [...table.querySelectorAll("tr")]; } catch { rows = []; }
    }
    return rows
      .filter(row => [...row.children].some(cell => cell.tagName === "TD"))
      .filter(row => !String(row.className ?? "").includes("jqgfirstrow"))
      // 合计行（footrow）不是数据行：没有数据时它照样有值，不能当成记录。
      .filter(row => !String(row.className ?? "").includes("footrow"));
  };
  const cellsOf = row => [...row.children].filter(cell => cell.tagName === "TD");
  // 隐藏列：不出值，但索引照旧对齐。
  const hiddenCell = node => {
    if (!node) return false;
    let flag = null;
    try { flag = node.getAttribute("hidden"); } catch { flag = null; }
    if (flag !== null) return true;
    let style = "";
    try { style = String(node.getAttribute("style") ?? ""); } catch { style = ""; }
    if (/display\s*:\s*none/i.test(style)) return true;
    let detached = false;
    try { detached = "offsetParent" in node && node.offsetParent === null; } catch { detached = false; }
    return detached;
  };
  const parentOf = node => {
    let up = null;
    try { up = node.parentElement !== undefined ? node.parentElement : node.parent; } catch { up = null; }
    return up ?? null;
  };
  const tablesWithin = (node, name) => {
    let found = [];
    try { found = [...node.querySelectorAll("table")].filter(table => hasClass(table, name)); } catch { found = []; }
    return found;
  };

  let tables = [];
  try { tables = [...doc.querySelectorAll("table")]; } catch {
    return { state: "frame_unreadable", reason: "table_query_failed" };
  }
  // 只认 jqGrid 这一对表：普通布局表、分页条、任何没有 ui-jqgrid- 前缀的表一律不看。
  const gridTables = tables.filter(table => classTokens(table).some(token => token.startsWith("ui-jqgrid-")));
  const htables = tables.filter(table => hasClass(table, "ui-jqgrid-htable"));
  if (!htables.length) {
    return {
      state: "table_not_found",
      frame_path: framePath,
      table_count: tables.length,
      jqgrid_table_count: gridTables.length,
    };
  }
  const headerSets = htables.map(table => {
    const cells = headerCells(table);
    return { table, cells, labels: cells.map(readText) };
  });
  const declared = Array.isArray(args.columns) && args.columns.length ? args.columns : null;
  const expected = declared ? declared.map(pair => pair[0]) : null;
  let candidates = headerSets;
  if (expected) {
    // 表头文字必须逐字匹配：不模糊匹配、不猜。
    candidates = headerSets.filter(set => expected.every(label => set.labels.includes(label)));
    if (!candidates.length) {
      return {
        state: "columns_unverified",
        frame_path: framePath,
        expected_columns: expected,
        found_headers: headerSets.map(set => set.labels).slice(0, 5),
      };
    }
  }
  if (candidates.length > 1) {
    // 同一文档里有多张 jqGrid（例如主表 + 汇总表）：取可见表头最多的那张，仍然并列才报歧义。
    const visibleCount = set => set.cells.filter(cell => !hiddenCell(cell)).length;
    const ranked = candidates
      .map(set => ({ set, visible: visibleCount(set), total: set.labels.length }))
      .sort((left, right) => right.visible - left.visible || right.total - left.total);
    if (ranked[0].visible === ranked[1].visible && ranked[0].total === ranked[1].total) {
      return { state: "structure_unverified", reason: "ambiguous_header_sets", sets: candidates.length };
    }
    candidates = [ranked[0].set];
  }
  const chosen = candidates[0];
  const headerCount = chosen.labels.length;
  if (!headerCount) {
    return { state: "structure_unverified", reason: "jqgrid_header_row_missing", frame_path: framePath };
  }

  // 数据表必须和表头表同属一个 jqGrid 视图：逐层向上找只含一张数据表的祖先。
  let bodyTable = null;
  let scope = null;
  let scopeError = null;
  for (let node = chosen.table; node; node = parentOf(node)) {
    const inner = tablesWithin(node, "ui-jqgrid-btable");
    if (inner.length === 1) { bodyTable = inner[0]; scope = node; break; }
    if (inner.length > 1) { scopeError = { reason: "ambiguous_body_tables", tables: inner.length }; break; }
  }
  if (scopeError) {
    return { state: "structure_unverified", ...scopeError };
  }
  if (!bodyTable) {
    return { state: "structure_unverified", reason: "jqgrid_body_table_missing", frame_path: framePath };
  }
  const frozenTables = tablesWithin(scope, "ui-jqgrid-ftable");

  const mainRows = bodyRows(bodyTable);
  const nonEmptyCells = list => list.reduce(
    (sum, row) => sum + cellsOf(row).filter(cell => readText(cell) !== "").length, 0);
  const frozenRows = frozenTables.flatMap(table => bodyRows(table));
  const mainNonEmpty = nonEmptyCells(mainRows);
  const frozenNonEmpty = nonEmptyCells(frozenRows);

  // 按索引对齐：数据行单元格数必须等于表头 th 数，对不上绝不取错位的值。
  const mismatch = mainRows.find(row => cellsOf(row).length !== headerCount);
  if (mismatch) {
    return {
      state: "structure_unverified",
      reason: "cell_count_mismatch",
      header_columns: headerCount,
      row_columns: cellsOf(mismatch).length,
      rows: mainRows.length,
    };
  }

  // 冻结列表保守处理：主表没有数据而冻结表有数据时不猜着合并。
  if (mainNonEmpty === 0 && frozenNonEmpty > 0) {
    return {
      state: "structure_unverified",
      reason: "frozen_columns_unverified",
      frame_path: framePath,
      header_columns: headerCount,
      body_rows: mainRows.length,
      body_non_empty_cells: mainNonEmpty,
      frozen_rows: frozenRows.length,
      frozen_non_empty_cells: frozenNonEmpty,
    };
  }

  // jqGrid 的复选框列没有表头文字，单元格里只有勾选框：整列跳过，不当作数据列。
  const checkboxColumns = [];
  chosen.labels.forEach((label, index) => {
    if (label !== "" || !mainRows.length) return;
    const onlyCheckbox = mainRows.every(row => {
      const cell = cellsOf(row)[index];
      if (!cell) return false;
      let inputs = [];
      try { inputs = [...cell.querySelectorAll("input")]; } catch { inputs = []; }
      return inputs.length > 0
        && inputs.every(input => String(input.getAttribute("type") ?? "").toLowerCase() === "checkbox")
        && readText(cell) === "";
    });
    if (onlyCheckbox) checkboxColumns.push(index);
  });

  const fieldOf = new Map();
  if (declared) for (const [label, field] of declared) fieldOf.set(label, field);
  const columns = [];
  const hiddenColumns = [];
  const droppedDuplicates = [];
  const keptLabelIndex = new Map();
  chosen.labels.forEach((label, index) => {
    if (hiddenCell(chosen.cells[index])) {
      hiddenColumns.push({ index, kind: "hidden", label });
      return;
    }
    if (checkboxColumns.includes(index)) return;
    // 冻结列会让同一个表头文字出现两次：只保留第一次出现的那一列。
    if (label !== "" && keptLabelIndex.has(label)) {
      droppedDuplicates.push({ index, label, kind: "duplicate", kept_index: keptLabelIndex.get(label) });
      return;
    }
    if (label !== "") keptLabelIndex.set(label, index);
    columns.push({ field: fieldOf.get(label) ?? "col_" + index, label, index });
  });

  // 声明过的列必须在表头里存在；被隐藏或被重复丢弃的列不算失败，如实记进 skipped_columns。
  if (expected) {
    const present = new Set(chosen.labels);
    const missing = expected.filter(label => !present.has(label));
    if (missing.length) {
      return {
        state: "columns_unverified",
        frame_path: framePath,
        expected_columns: expected,
        missing_columns: missing,
        found_headers: headerSets.map(set => set.labels).slice(0, 5),
      };
    }
  }
  let visibilityUnverified = false;
  if (!columns.length && headerCount) {
    // 整张表的表头都被判成隐藏：多半是表在未激活的页签里，可见性判不准。
    // 这时改为不过滤隐藏列（值照原样输出），并如实标注可见性未核验，而不是直接判失败。
    hiddenColumns.length = 0;
    droppedDuplicates.length = 0;
    keptLabelIndex.clear();
    chosen.labels.forEach((label, index) => {
      if (checkboxColumns.includes(index)) return;
      if (label !== "" && keptLabelIndex.has(label)) {
        droppedDuplicates.push({ index, label, kind: "duplicate", kept_index: keptLabelIndex.get(label) });
        return;
      }
      if (label !== "") keptLabelIndex.set(label, index);
      columns.push({ field: fieldOf.get(label) ?? "col_" + index, label, index });
    });
    visibilityUnverified = true;
  }
  if (!columns.length) {
    return {
      state: "structure_unverified",
      reason: "no_visible_columns",
      frame_path: framePath,
      header_columns: headerCount,
    };
  }
  const duplicated = columns.find((column, position) =>
    columns.findIndex(other => other.field === column.field) !== position);
  if (duplicated) {
    return { state: "structure_unverified", reason: "duplicate_field", field: duplicated.field };
  }

  const outRows = mainNonEmpty > 0
    ? mainRows.map(row => {
        const cells = cellsOf(row);
        const out = {};
        for (const column of columns) out[column.field] = readText(cells[column.index]);
        return out;
      })
    : [];

  const findMarker = () => {
    const emptyWords = ["没有数据", "暂无数据", "没有记录", "暂无记录", "无数据", "没有查询到数据", "暂无查询结果"];
    let nodes = [];
    try { nodes = [...doc.querySelectorAll("div,td,span,p")]; } catch { nodes = []; }
    for (const node of nodes) {
      const text = readText(node);
      if (emptyWords.includes(text)) return { kind: "text", text };
      const className = String(node.className ?? "");
      if (/(^|\s)(ui-jqgrid-emptytext|ui-jqgrid-empty|empty-text|jqgrid-empty)/.test(className) && text) {
        return { kind: "class", text: text.slice(0, 40) };
      }
    }
    return null;
  };

  let emptyMarker = null;
  let markerMissing = false;
  if (!outRows.length) {
    emptyMarker = findMarker();
    if (!emptyMarker) {
      // 有行但全是空格子：结构没读对，照旧报未核验。
      if (mainRows.length || frozenRows.length) {
        return {
          state: "structure_unverified",
          reason: "empty_without_marker",
          frame_path: framePath,
          header_columns: headerCount,
        };
      }
      // 一行数据都没有（只有表头、占位行与合计行）：等满期限后据此判空。
      markerMissing = true;
      emptyMarker = { kind: "no_data_rows", text: "主表与冻结表均无数据行（只有表头、占位行与合计行）" };
    }
  }

  let totalRecordsText = null;
  try {
    for (const node of doc.querySelectorAll("div,td,span")) {
      const text = readText(node);
      if (text.length > 40) continue;
      if (/^(?:共\s*)?\d+\s*条/.test(text) || /^\d+\s*\/\s*\d+$/.test(text)) {
        totalRecordsText = text;
        break;
      }
    }
  } catch {}

  const optionsOf = id => {
    if (!id) return null;
    let select = null;
    try { select = doc.getElementById(id); } catch { select = null; }
    if (!select) return { state: "missing", id };
    let options = [];
    try { options = [...select.querySelectorAll("option")]; } catch { options = []; }
    let index = -1;
    try { index = typeof select.selectedIndex === "number" ? select.selectedIndex : -1; } catch { index = -1; }
    const selected = index >= 0 && options[index] ? readText(options[index]) : null;
    return { state: "ok", id, options: options.map(readText), selected };
  };

  let frameQueryKeys = [];
  try {
    const search = doc.location ? doc.location.search ?? "" : "";
    frameQueryKeys = [...new Set([...new URLSearchParams(search).keys()])].sort();
  } catch {}

  return {
    state: "ok",
    frame_path: framePath,
    frame_query_keys: frameQueryKeys,
    table: {
      state: "ok",
      columns,
      columns_source: declared ? "expected_labels" : "page_headers_unverified",
      columns_visibility: visibilityUnverified ? "unverified" : "verified",
      grids_in_scope: gridsInScope,
      rows: outRows,
      empty: outRows.length === 0,
      empty_marker: emptyMarker ? emptyMarker.text : null,
      empty_marker_kind: emptyMarker ? emptyMarker.kind : null,
      marker_missing: markerMissing,
      skipped_columns: [
        ...checkboxColumns.map(index => ({ index, kind: "checkbox" })),
        ...hiddenColumns,
      ],
      dropped_duplicate_columns: droppedDuplicates,
      frozen_table: { tables: frozenTables.length, rows: frozenRows.length, non_empty_cells: frozenNonEmpty },
      extra_columns: columns.filter(column => !fieldOf.has(column.label)).map(column => column.label),
      total_records_text: totalRecordsText,
    },
    controls: {
      function: optionsOf(args.functionSelect ?? null),
      year: optionsOf(args.yearSelect ?? null),
    },
  };
}

async function reimbursePage(task, newSpace) {
  const tabs = await task.tabs();
  const serviceTabs = tabs.filter(tab => {
    try {
      const url = new URL(tab.url);
      return url.origin === reimburseOrigin || (url.protocol === "https:" && authHosts.includes(url.hostname));
    } catch {
      return false;
    }
  });
  const blank = tabs.length === 1 && tabs[0].url === "about:blank";
  const fresh = newSpace && tabs.length === 1 && (await task.pages()).length === 1;
  let target = serviceTabs.length === 1 ? serviceTabs[0] : null;
  if (!target && !serviceTabs.length && (blank || fresh)) target = tabs[0];
  if (!target) {
    return { state: "reimburse_tab_ambiguous", tabs: tabs.length, service_tabs: serviceTabs.length };
  }
  const page = target.label ? task.page(target.label) : await task.adopt(target.page);
  return { state: "ok", page };
}

// 进平台入口：已经在框架页上就不重复打开；停在登录页一律交给 campus.js 的结论。
async function reimburseEnter(page) {
  const probe = { origin: reimburseOrigin, menuFunction: reimburseMenuFunction };
  const first = await page.evaluate(reimburseTopView, probe).catch(() => null);
  if (!first || !first.origin_ok) {
    if (await open(page, reimburseEntry)) return { state: "login_required", reason: "signon_page" };
  } else if (await atLogin(page)) {
    return { state: "login_required", reason: "signon_page" };
  }
  const deadline = Date.now() + reimburseWaitMs;
  let last = first;
  while (Date.now() < deadline) {
    const view = await page.evaluate(reimburseTopView, probe).catch(() => null);
    if (view) {
      last = view;
      if (view.origin_ok && view.menu_function) return { state: "ok", view };
    }
    if (await atLogin(page)) return { state: "login_required", reason: "signon_page" };
    await reimburseSleep();
  }
  if (last && last.origin_ok && !last.menu_function) {
    return { state: "menu_function_missing", name: reimburseMenuFunction, path: last.path };
  }
  return { state: "platform_entry_unverified", href_origin: last?.href_origin ?? null, path: last?.path ?? null };
}

// 等目标 frame 加载完再读：loading 只表示还在等，不是最终结论。
async function reimburseRead(page, framePath, view, scopePath = null) {
  // 表格是异步填充的：表还没出来、或主表暂时没行时继续等，到期限才下结论。
  const notReady = value => {
    if (!value || typeof value !== "object") return false;
    if (value.state === "loading" || value.state === "frame_not_loaded" || value.state === "table_not_found") return true;
    if (value.state === "ok" && value.table && value.table.marker_missing === true) return true;
    if (value.state !== "structure_unverified") return false;
    return ["jqgrid_header_row_missing", "jqgrid_body_table_missing", "empty_without_marker", "frozen_columns_unverified", "ambiguous_grids", "no_visible_columns"]
      .includes(value.reason ?? "");
  };
  const probe = {
    origin: reimburseOrigin,
    framePath,
    scopePath,
    columns: view.columns,
    functionSelect: view.function_select,
    yearSelect: view.year_select,
  };
  const deadline = Date.now() + reimburseWaitMs;
  let last = null;
  while (Date.now() < deadline) {
    const state = await page.evaluate(reimburseFrameView, probe).catch(() => null);
    if (state) {
      last = state;
      // 读到一半被踢回登录页：结论仍然只能由 campus.js 的 atLogin 给。
      if (state.state === "origin_unverified" && await atLogin(page)) {
        return { state: "login_required", reason: "signon_page" };
      }
      // 菜单切换是异步的：目标 frame 还没出现时继续等，到期限才下结论。
      if (!notReady(state)) return state;
    }
    if (await atLogin(page)) return { state: "login_required", reason: "signon_page" };
    await reimburseSleep();
  }
  if (last && last.state === "loading") return { state: "frame_not_loaded", reason: "timeout", ready: last.ready ?? null };
  return last ?? { state: "frame_not_loaded", reason: "timeout" };
}

async function reimburseFollow(page, view) {
  // 目标 frame 出现之前一直重试：平台切菜单是异步的，只试一次必然踩空。
  const deadline = Date.now() + reimburseWaitMs;
  let found = null;
  while (Date.now() < deadline) {
    found = await page.evaluate(reimburseMenuTarget, {
      origin: reimburseOrigin, framePath: view.frame_path, label: view.menu_label,
    }).catch(() => null);
    if (found && found.state !== "frame_not_loaded" && found.state !== "menu_item_not_found") break;
    if (await atLogin(page)) return { state: "login_required", reason: "signon_page" };
    await reimburseSleep();
  }
  if (!found) return { state: "menu_item_not_found", label: view.menu_label, reason: "evaluate_failed" };
  if (found.state !== "ok") return found;
  if (found.handler) {
    const invoked = await page.evaluate(reimburseMenuInvoke, {
      origin: reimburseOrigin, framePath: view.frame_path, name: found.handler.name,
      args: found.handler.args ?? [], handler: found.handler,
    }).catch(() => null);
    if (!invoked || invoked.state !== "ok") {
      return invoked ?? { state: "menu_switch_failed", reason: "evaluate_failed" };
    }
    const read = await reimburseRead(page, null, view, view.frame_path);
    if (read.state === "ok") {
      return { ...read, menu: { label: view.menu_label, handler: found.handler.name, path: read.frame_path } };
    }
    return read;
  }
  const moved = await page.evaluate(reimburseFrameNavigate, {
    origin: reimburseOrigin, framePath: view.frame_path, url: found.url, path: found.path,
  }).catch(() => null);
  if (!moved || moved.state !== "ok") {
    return moved ?? { state: "menu_target_unloaded", path: found.path, reason: "evaluate_failed" };
  }
  const read = await reimburseRead(page, found.path, view);
  if (read.state === "ok") {
    return { ...read, menu: { label: view.menu_label, path: found.path, query_keys: found.query_keys } };
  }
  return read.state === "frame_not_loaded"
    ? { ...read, state: "menu_target_unloaded", path: found.path }
    : read;
}

// 只读边界内做不到的事一律如实报 unverified，不猜、不代填。
function reimburseRequestedMismatch(viewKey, controls, options) {
  if (viewKey !== "projects") return null;
  const wanted = [];
  if (options.function) wanted.push({ flag: "--function", want: options.function, control: controls.function });
  if (options.year) wanted.push({ flag: "--year", want: options.year, control: controls.year });
  for (const entry of wanted) {
    const control = entry.control;
    if (!control || control.state !== "ok") {
      return { state: "unverified", reason: "control_missing", flag: entry.flag, want: entry.want };
    }
    if (control.selected !== entry.want) {
      return {
        state: "unverified",
        reason: "switch_requires_form_data",
        flag: entry.flag,
        want: entry.want,
        selected: control.selected,
        options: control.options,
      };
    }
  }
  return null;
}

async function run() {
  const command = input.command === "reimbursements" || input.command === "remuneration" || input.command === "projects"
    ? input.command
    : null;
  const viewKey = command === "reimbursements" && input.history === true ? "reimbursements_history" : command;
  const view = viewKey ? reimburseViews[viewKey] : null;
  if (!view) {
    emit({ state: "unknown_command", space: input.space ?? null, new_space: false });
    return;
  }
  // 跟随菜单的视图每次用独立的新空间：复用空间里平台自己的页签缓存会让页面打不开。
  const spaceName = view.menu_label ? reimburseSpace + "-" + Date.now().toString(36) : reimburseSpace;
  const lookup = await lookupTask(spaceName, "reimburse_space_missing");
  if (!lookup) return;
  const { task, newSpace } = lookup;
  const finishIfOwn = async () => {
    if (!view.menu_label || !newSpace) return;
    try { await task.finish({ keep: [] }); } catch {}
  };
  try {
    const picked = await reimbursePage(task, newSpace);
    if (picked.state !== "ok") {
      emit({ command, view: viewKey, ...picked, space: task.spaceId, new_space: newSpace });
      return;
    }
    const page = picked.page;
    const entered = await reimburseEnter(page);
    if (entered.state !== "ok") {
      if (entered.state === "login_required") await task.handOff();
      emit({ command, view: viewKey, entry: reimburseEntry, ...entered, space: task.spaceId, new_space: newSpace });
      return;
    }
    const switched = await page.evaluate(reimburseMenuSwitch, {
      menuFunction: reimburseMenuFunction, code: view.code,
    }).catch(() => null);
    if (!switched || switched.state !== "ok") {
      emit({
        command, view: viewKey, entry: reimburseEntry, menu_code: view.code,
        ...(switched ?? { state: "menu_switch_failed", reason: "evaluate_failed" }),
        space: task.spaceId, new_space: newSpace,
      });
      return;
    }
    const read = view.menu_label ? await reimburseFollow(page, view) : await reimburseRead(page, view.frame_path, view);
    if (read.state !== "ok") {
      if (read.state === "login_required") await task.handOff();
      emit({
        command, view: viewKey, entry: reimburseEntry, menu_code: view.code, ...read,
        space: task.spaceId, new_space: newSpace,
      });
      return;
    }
    const mismatch = reimburseRequestedMismatch(viewKey, read.controls ?? {}, {
      function: input["function"] ?? "", year: input.year ?? "",
    });
    if (mismatch) {
      emit({
        command, view: viewKey, entry: reimburseEntry, menu_code: view.code,
        frame: { state: "ok", path: read.frame_path, query_keys: read.frame_query_keys ?? [] },
        ...mismatch, space: task.spaceId, new_space: newSpace,
      });
      return;
    }
    emit({
      command,
      view: viewKey,
      entry: reimburseEntry,
      menu_code: view.code,
      frame: { state: "ok", path: read.frame_path, query_keys: read.frame_query_keys ?? [], menu: read.menu ?? null },
      table: read.table,
      controls: read.controls ?? {},
      state: read.table.empty ? "no_records" : "ok",
      amount_unit: "unverified",
      pagination_semantics: "unverified",
      notes: reimburseNotes(viewKey),
      space: task.spaceId,
      new_space: newSpace,
    });
  } catch {
    emit({ state: "browser_error", command, space: task.spaceId, new_space: newSpace });
  } finally {
    await finishIfOwn();
  }
}
try { await run(); }
catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }

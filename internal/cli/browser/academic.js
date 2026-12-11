
const academicOrigin = "https://ehall.seu.edu.cn";
// 入口是实测过的精确 HTTPS 业务页，不做前缀或包含匹配。
const academicEntries = {
  exams: "/gsapp/sys/wdksapp/*default/index.do",
  timetable: "/gsapp/sys/kbcxappseu/*default/index.do",
};
// 实测：点开「课表查看」后 location.pathname 不变，仍是上面的入口路径；
// 入口态与详情态只能靠页面证据区分，不能靠路由。
const academicSpaces = {
  exams: "东南大学研究生考试安排",
  timetable: "东南大学研究生课表",
};
const academicMissing = {
  exams: "exams_space_missing",
  timetable: "timetable_space_missing",
};
// 考试列表请求路径来自真实页面；空状态必须同时有它的同源成功响应。
const examsListPath = "/gsapp/sys/wdksapp/modules/ksxxck/getWdksxx.do";
const examsEmptyText = "暂无考试信息";
const examsTermSelector = "#ksxxckXnXqSpan";
const examsTipSelector = "#noneTip h3";
// 个人考试与考查课程的独立容器；监考容器 #ksxxck-jk-table 一律不查。
const examsContainerSelector = "#ksxxck-ks-table, #ksxxck-kcks-table";
const timetableEntryText = "课表查看";
// 详情页表头是实测的固定 11 列，顺序不可变；正文里的 .bh-* 学年控件不读，
// 学期一律不从正文推测。
const timetableHeaders = [
  "学年学期", "课程代码", "课程名称", "班级名称", "校区", "开课单位",
  "上课方式", "任课教师", "上课人数", "上课时间地点", "备注",
];
const timetableTableSelector = "table.zero-grid";
const timetableColspan = "11";
const timetableEmptyText = "没有数据显示！";
// 空状态与有记录都要求本页面有同源 xswsckbkc.do 的 2xx 响应。
const timetableListPath = "/gsapp/sys/kbcxappseu/modules/xskcb/xswsckbkc.do";
// 普通行的 11 个可见 td 与表头一一对应；只读这些显示列，不读证件号，
// 单元格内带链接的行一律不读。
const timetableCourseFields = [
  "year_term", "course_code", "course_name", "class_name", "campus", "department",
  "mode", "teacher", "enrollment", "schedule", "remark",
];

function academicRoute() {
  return { origin: location.origin, pathname: location.pathname };
}

// 只认精确路径；星号可能被百分号编码，两种写法都接受，其余一律拒绝。
function sameAcademicPath(pathname, entry) {
  try {
    return decodeURIComponent(pathname) === entry;
  } catch {
    return pathname === entry;
  }
}

// 考试页：学期只认 #ksxxckXnXqSpan；空状态只认 #noneTip 里精确的 h3
// 「暂无考试信息」，并且必须有本页同源 getWdksxx.do 的 2xx 响应。
// 非空记录来自个人考试和考查课程的可见表格。表头识别字段，数据列按同一顺序读取。
function examsView({ origin, path, listPath, emptyText, termSelector, tipSelector, containerSelector }) {
  if (location.origin !== origin) return { state: "origin_unverified" };
  let current;
  try { current = decodeURIComponent(location.pathname); } catch { current = location.pathname; }
  if (current !== path) return { state: "route_unverified" };
  const text = node => (node.textContent ?? "").trim().replace(/\s+/g, " ");
  const visible = node => node.getClientRects().length > 0;
  const termNodes = [...document.querySelectorAll(termSelector)].filter(visible);
  if (termNodes.length !== 1) return { state: "term_unverified" };
  const match = text(termNodes[0]).match(/^(\d{4})-(\d{4})学年\s*(\S+)$/);
  if (!match) return { state: "term_unverified" };
  const term = { year: match[1] + "-" + match[2], season: match[3] };
  const emptyHeads = [...document.querySelectorAll(tipSelector)]
    .filter(node => visible(node) && text(node) === emptyText);
  const containers = [...document.querySelectorAll(containerSelector)].filter(visible);
  const requests = performance.getEntriesByType("resource").some(request => {
    if (!["xmlhttprequest", "fetch"].includes(request.initiatorType)) return false;
    if (!(request.responseStatus >= 200 && request.responseStatus < 300) || !(request.responseEnd > 0)) return false;
    let url;
    try { url = new URL(request.name); } catch { return false; }
    return url.origin === origin && url.pathname === listPath;
  });
  if (!requests) return { state: "exams_data_unverified", term };
  if (emptyHeads.length > 1) return { state: "empty_unverified", term };
  if (emptyHeads.length === 1) {
    if (containers.some(container => container.classList.contains("jqx-grid") ||
      [...container.querySelectorAll("table.jqx-grid-table")].some(visible))) {
      return { state: "exams_table_unverified", term };
    }
    return { state: "ok", scope: "current_term", term, empty: true, exams: [] };
  }
  const columns = new Map([
    ["课程名称", "course_name"], ["课程", "course_name"], ["课程代码", "course_code"], ["课程编号", "course_code"],
    ["考试日期", "date"], ["考试时间", "time"], ["考试起止时间", "time"], ["考试地点", "location"],
    ["考试教室", "location"], ["考场", "location"], ["校区", "campus"], ["考试校区", "campus"],
    ["座位号", "seat"], ["考试座位号", "seat"],
  ]);
  const exams = [];
  for (const container of containers) {
    const kind = container.id === "ksxxck-kcks-table" ? "assessment" : "exam";
    const tables = [...container.querySelectorAll("table.jqx-grid-table")].filter(visible);
    if (tables.length !== 1) continue;
    const headers = [...container.querySelectorAll(".jqx-grid-column-header")].filter(visible);
    const fields = (headers.length ? headers : [...tables[0].querySelectorAll("thead th")].filter(visible))
      .map(node => columns.get(text(node)));
    const recognized = fields.filter(Boolean);
    if (!recognized.includes("course_name") || new Set(recognized).size !== recognized.length) continue;
    for (const row of [...tables[0].querySelectorAll("tbody > tr")].filter(visible)) {
      const cells = [...row.querySelectorAll(":scope > td")].filter(visible);
      if (cells.length !== fields.length) continue;
      const exam = { kind };
      for (const [index, field] of fields.entries()) {
        if (field) exam[field] = text(cells[index]);
      }
      if (exam.course_name) exams.push(exam);
    }
  }
  if (!exams.length) return { state: "exams_rows_unverified", term };
  return { state: "ok", scope: "current_term", term, empty: false, exams };
}

// 课表入口页：只要求唯一可见且文本精确为「课表查看」的 a.j-row-edit。
// 不读 h2、不读 .bh-* 学年控件、不查任何 jqx-grid 行（那是选择个人记录的列表）。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function timetableEntryView({ origin, path, entryText }) {
  if (location.origin !== origin) return { state: "origin_unverified" };
  let current;
  try { current = decodeURIComponent(location.pathname); } catch { current = location.pathname; }
  if (current !== path) return { state: "route_unverified" };
  const text = node => (node.textContent ?? "").trim().replace(/\s+/g, " ");
  const visible = node => node.getClientRects().length > 0;
  const links = [...document.querySelectorAll("a.j-row-edit")].filter(visible).map(text);
  if (links.length !== 1 || links[0] !== entryText) {
    return { state: "timetable_entry_unverified" };
  }
  return { state: "ok" };
}

// 课表详情页（与入口同路径）：只读唯一可见 table.zero-grid 的 THEAD，必须正好
// 是实测的 11 列且顺序一致。tbody 的每一行必须可归类：
//   空标记行——唯一可见单元格是 td[colspan='11'] 且文本精确为「没有数据显示！」；
//   普通行——恰 11 个可见 td、单元格内无链接，按表头顺序读成已显示列。
// 两种情况都要求本页面有同源 xswsckbkc.do 的 2xx 响应；缺核心列（课程名称、
// 课程代码、上课时间地点）或空标记与普通行混排一律 rows_unverified，不猜。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function timetableDetailView({ origin, path, listPath, tableSelector, expected, emptyText, colspan, fields }) {
  if (location.origin !== origin) return { state: "origin_unverified" };
  let current;
  try { current = decodeURIComponent(location.pathname); } catch { current = location.pathname; }
  if (current !== path) return { state: "route_unverified" };
  const text = node => (node.textContent ?? "").trim().replace(/\s+/g, " ");
  const visible = node => node.getClientRects().length > 0;
  const tables = [...document.querySelectorAll(tableSelector)].filter(visible);
  if (tables.length !== 1) return { state: "timetable_table_unverified" };
  const headRows = [...tables[0].querySelectorAll("thead tr")].filter(visible);
  if (headRows.length !== 1) return { state: "timetable_table_unverified" };
  const headers = [...headRows[0].querySelectorAll("th")].map(text);
  if (headers.length !== expected.length || headers.some((value, index) => value !== expected[index])) {
    return { state: "timetable_table_unverified" };
  }
  const cellsOf = row => [...row.querySelectorAll("td")].filter(visible);
  const isMarker = row => {
    const cells = cellsOf(row);
    return cells.length === 1 && cells[0].getAttribute("colspan") === colspan
      && text(cells[0]) === emptyText;
  };
  const bodyRows = [...tables[0].querySelectorAll("tbody tr")].filter(visible);
  if (!bodyRows.length) return { state: "timetable_rows_unverified" };
  const markers = bodyRows.filter(isMarker);
  const courses = [];
  for (const row of bodyRows) {
    if (isMarker(row)) continue;
    const cells = cellsOf(row);
    if (cells.length !== fields.length) return { state: "timetable_rows_unverified" };
    // 单元格里的链接（详情页、附件等）一律不读。
    if (cells.some(cell => cell.querySelector("a"))) return { state: "timetable_rows_unverified" };
    const course = {};
    fields.forEach((field, index) => { course[field] = text(cells[index]); });
    if (!course.course_name || !course.course_code || !course.schedule) {
      return { state: "timetable_rows_unverified" };
    }
    courses.push(course);
  }
  if (markers.length > 1 || (markers.length === 1 && courses.length)) {
    return { state: "timetable_rows_unverified" };
  }
  const requests = performance.getEntriesByType("resource").filter(request => {
    if (!["xmlhttprequest", "fetch"].includes(request.initiatorType)) return false;
    if (!(request.responseStatus >= 200 && request.responseStatus < 300)) return false;
    if (!(request.responseEnd > 0)) return false;
    let url;
    try { url = new URL(request.name); } catch { return false; }
    return url.origin === origin && url.pathname === listPath;
  });
  if (!requests.length) return { state: "empty_unverified" };
  return { state: "ok", scope: "course_table_headers", headers, empty: markers.length === 1, courses };
}

// 只有连续两次读到相同的成功结果才提前稳定；任何错误状态都不提前返回
// （两次错误往往是加载竞态），一直等到超时再看最后读到的状态。
// 超时仍无稳定成功结果时：最后读到的是错误状态就报它，否则报 stale_unverified。
async function settleAcademic(page, view, options, timeout = 12000) {
  const deadline = Date.now() + timeout;
  let previous = null;
  let last = null;
  while (Date.now() < deadline) {
    const result = await page.evaluate(view, options).catch(() => null);
    if (result) {
      const signature = JSON.stringify(result);
      if (result.state === "ok" && signature === previous) return result;
      previous = signature;
      last = result;
    } else {
      previous = null;
      last = null;
    }
    await new Promise(resolve => setTimeout(resolve, 250));
  }
  if (last && last.state !== "ok") return last;
  return { state: "stale_unverified" };
}

// 只打开精确入口；统一认证重定向按 atLogin 交回给已有的 handoff 流程。
async function readExams(page, timeout) {
  const entry = academicEntries.exams;
  const onEntry = route => !!route && route.origin === academicOrigin
    && sameAcademicPath(route.pathname, entry);
  if (await atLogin(page)) return { state: "login_required" };
  if (!onEntry(await page.evaluate(academicRoute).catch(() => null))) {
    if (await open(page, academicOrigin + entry)) return { state: "login_required" };
    if (!onEntry(await page.evaluate(academicRoute).catch(() => null))) {
      return { state: "route_unverified" };
    }
  }
  return await settleAcademic(page, examsView, {
    origin: academicOrigin, path: entry, listPath: examsListPath, emptyText: examsEmptyText,
    termSelector: examsTermSelector, tipSelector: examsTipSelector,
    containerSelector: examsContainerSelector,
  }, timeout);
}

// 入口与详情同路径：先等正向证据——已加载的详情表，或唯一可见的「课表查看」。
// 只有入口态才点击那一条链接；点完再等详情表的成功结果。
async function readTimetable(page, timeout) {
  const entry = academicEntries.timetable;
  const onEntry = route => !!route && route.origin === academicOrigin
    && sameAcademicPath(route.pathname, entry);
  if (await atLogin(page)) return { state: "login_required" };
  if (!onEntry(await page.evaluate(academicRoute).catch(() => null))) {
    if (await open(page, academicOrigin + entry)) return { state: "login_required" };
    if (!onEntry(await page.evaluate(academicRoute).catch(() => null))) {
      return { state: "route_unverified" };
    }
  }
  const entryOptions = { origin: academicOrigin, path: entry, entryText: timetableEntryText };
  const detailOptions = {
    origin: academicOrigin, path: entry, listPath: timetableListPath,
    tableSelector: timetableTableSelector, expected: timetableHeaders,
    emptyText: timetableEmptyText, colspan: timetableColspan, fields: timetableCourseFields,
  };
  const deadline = Date.now() + timeout;
  let last = null;
  let entrySeen = false;
  while (Date.now() < deadline) {
    const detail = await page.evaluate(timetableDetailView, detailOptions).catch(() => null);
    if (detail) {
      last = detail;
      if (detail.state === "ok") return detail;
    }
    const entryView = await page.evaluate(timetableEntryView, entryOptions).catch(() => null);
    if (entryView) {
      last = entryView;
      if (entryView.state === "ok") { entrySeen = true; break; }
    }
    await new Promise(resolve => setTimeout(resolve, 250));
  }
  if (!entrySeen) return last && last.state !== "ok" ? last : { state: "stale_unverified" };
  // 唯一的交互：点开「课表查看」这一条链接，不提交任何表单。
  await page.click("css=a.j-row-edit >> nth=0", { label: "打开课表查看" });
  return await settleAcademic(page, timetableDetailView, detailOptions, timeout);
}

async function readAcademic(page, kind, timeout = 12000) {
  if (kind === "exams") return await readExams(page, timeout);
  if (kind === "timetable") return await readTimetable(page, timeout);
  return { state: "unknown_kind" };
}

async function run() {
  const kind = input.kind;
  if (!Object.hasOwn(academicSpaces, kind)) {
    emit({ state: "unknown_kind", space: input.space ?? null, new_space: false });
    return;
  }
  const lookup = await lookupTask(academicSpaces[kind], academicMissing[kind]);
  if (!lookup) return;
  const { task, newSpace } = lookup;
  try {
    const tabs = await task.tabs();
    const serviceTabs = tabs.filter(tab => {
      try {
        const url = new URL(tab.url);
        return url.origin === academicOrigin
          || (url.protocol === "https:" && authHosts.includes(url.hostname));
      } catch {
        return false;
      }
    });
    const blank = tabs.length === 1 && tabs[0].url === "about:blank";
    // 新建空间的唯一初始标签是 chrome:，只在页面数也恰为 1 时接受。
    const fresh = newSpace && tabs.length === 1 && (await task.pages()).length === 1;
    let target = serviceTabs.length === 1 ? serviceTabs[0] : null;
    if (!target && !serviceTabs.length && (blank || fresh)) target = tabs[0];
    if (!target) {
      emit({ state: "academic_tab_ambiguous", space: task.spaceId, new_space: newSpace });
      return;
    }
    const page = target.label ? task.page(target.label) : await task.adopt(target.page);
    const outcome = await readAcademic(page, kind);
    if (outcome.state === "login_required") await task.handOff();
    emit({ ...outcome, entry: academicOrigin + academicEntries[kind], space: task.spaceId, new_space: newSpace });
  } catch {
    emit({ state: "browser_error", space: task.spaceId, new_space: newSpace });
  }
}
try { await run(); }
catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }

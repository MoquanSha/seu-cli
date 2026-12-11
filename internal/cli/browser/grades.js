
// 只读研究生成绩：按表 id 读四张表，表头逐字核验，汇总项按标签抓取。
// 不点任何按钮、不填任何输入框、不发任何请求、不下载任何东西。

const gradesSpace = "东南大学研究生成绩";
const gradesOrigin = "https://ehall.seu.edu.cn";
const gradesEntry = "/gsapp/sys/wdcjappseu/*default/index.do";

// 实测的四张表：id 唯一，表头文字与顺序必须逐字一致。
const gradesGroups = [
  { key: "degree_courses", id: "xwkTable", headers: ["课程", "课程学分", "成绩", "规格化成绩", "选修学期", "成绩属性"] },
  { key: "non_degree_courses", id: "xxkTable", headers: ["课程", "课程学分", "成绩", "规格化成绩", "选修学期", "成绩属性"] },
  { key: "compulsory", id: "bxkTable", headers: ["必修环节", "学分", "成绩"] },
  { key: "undergraduate", id: "bkcjTable", headers: ["课程名称", "课程学分", "选修学期", "成绩", "成绩属性"] },
];

// 汇总项按标签文字抓取相邻单元格；抓不到就缺省并写进 notes，绝不猜。
const gradesSummaryLabels = [
  { key: "normalized_average", label: "规格化平均成绩" },
  { key: "degree_credits", label: "学位学分" },
  { key: "elective_credits", label: "选修学分" },
];

function gradesRoute() {
  return { origin: location.origin, pathname: location.pathname };
}

// 只认精确路径；星号可能被百分号编码，两种写法都接受，其余一律拒绝。
function sameGradesPath(pathname, entry) {
  try {
    return decodeURIComponent(pathname) === entry;
  } catch {
    return pathname === entry;
  }
}

// 成绩页视图。表头必须逐字匹配，认不出就报 columns_unverified；
// 每行单元格数必须等于表头数，否则报 structure_unverified 并带原因。
// 表头核验通过且一行数据都没有，才是「服务端确实没有」；解析不出来一律不算空。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function gradesView({ origin, path, groups, summaryLabels }) {
  if (location.origin !== origin) return { state: "unverified", reason: "origin_unverified" };
  let current;
  try { current = decodeURIComponent(location.pathname); } catch { current = location.pathname; }
  if (current !== path) return { state: "unverified", reason: "route_unverified" };
  const text = node => (node?.textContent ?? "").replace(/\s+/g, " ").trim();
  const visible = node => {
    try { return node.getClientRects().length > 0; } catch { return false; }
  };
  const out = {};
  for (const group of groups) {
    const matches = [...document.querySelectorAll("table#" + group.id)].filter(visible);
    if (matches.length !== 1) {
      return { state: "table_not_found", group: group.key, table: group.id, count: matches.length };
    }
    const rows = [...matches[0].querySelectorAll("tr")];
    const headerIndexes = rows.flatMap((row, index) => {
      const cells = [...row.children];
      return cells.length > 0 && cells.every(cell => cell.tagName === "TH") ? [index] : [];
    });
    if (headerIndexes.length !== 1) {
      return {
        state: "columns_unverified", group: group.key, table: group.id,
        reason: "header_row_unverified", header_rows: headerIndexes.length,
      };
    }
    const columns = [...rows[headerIndexes[0]].children].map(text);
    if (columns.length !== group.headers.length
      || columns.some((value, index) => value !== group.headers[index])) {
      return {
        state: "columns_unverified", group: group.key, table: group.id,
        reason: "header_text_mismatch", columns,
      };
    }
    const body = [];
    for (const [offset, row] of rows.slice(headerIndexes[0] + 1).entries()) {
      const cells = [...row.children];
      if (cells.some(cell => cell.tagName !== "TD" && cell.tagName !== "TH")) {
        return {
          state: "structure_unverified", group: group.key, table: group.id,
          reason: "unexpected_cell", row: offset,
        };
      }
      // 跨列或跨行的单元格无法与表头一一对应，一律不读。
      if (cells.some(cell => cell.hasAttribute?.("colspan") || cell.hasAttribute?.("rowspan"))) {
        return {
          state: "structure_unverified", group: group.key, table: group.id,
          reason: "spanned_cell", row: offset,
        };
      }
      if (cells.length !== columns.length) {
        return {
          state: "structure_unverified", group: group.key, table: group.id,
          reason: "cell_count_mismatch", row: offset,
          cells: cells.length, expected: columns.length,
        };
      }
      body.push(cells.map(text));
    }
    out[group.key] = { columns, rows: body };
  }
  const summary = {};
  const notes = [];
  for (const item of summaryLabels) {
    const hits = [...document.querySelectorAll("*")].filter(node =>
      node.children.length === 0 && visible(node) && text(node) === item.label);
    if (hits.length !== 1) {
      notes.push(item.key + ":" + (hits.length ? "label_ambiguous" : "label_missing"));
      continue;
    }
    const cell = hits[0].nextElementSibling;
    if (!cell || cell.tagName !== "TD" || cell.children.length !== 0) {
      notes.push(item.key + ":value_cell_unverified");
      continue;
    }
    const value = text(cell);
    if (!/^\d+(?:\.\d+)?$/.test(value)) {
      notes.push(item.key + ":value_shape_unverified");
      continue;
    }
    summary[item.key] = value;
  }
  return { state: "ok", groups: out, summary, notes };
}

// 连续两次读到完全相同的结果才认为页面稳定；错误状态不提前返回，
// 一直等到超时再看最后读到的状态。
async function settleGrades(page, view, options, timeout = 12000) {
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
  return { state: "unverified", reason: "unstable" };
}

// 只打开精确入口；统一认证重定向按 atLogin 交回给已有的 handoff 流程。
async function readGrades(page, timeout = 12000) {
  const onEntry = route => !!route && route.origin === gradesOrigin
    && sameGradesPath(route.pathname, gradesEntry);
  if (await atLogin(page)) return { state: "login_required" };
  if (!onEntry(await page.evaluate(gradesRoute).catch(() => null))) {
    if (await open(page, gradesOrigin + gradesEntry)) return { state: "login_required" };
    if (!onEntry(await page.evaluate(gradesRoute).catch(() => null))) {
      return { state: "unverified", reason: "route_unverified" };
    }
  }
  return await settleGrades(page, gradesView, {
    origin: gradesOrigin, path: gradesEntry,
    groups: gradesGroups, summaryLabels: gradesSummaryLabels,
  }, timeout);
}

async function run() {
  const lookup = await lookupTask(gradesSpace, "grades_space_missing");
  if (!lookup) return;
  const { task, newSpace } = lookup;
  try {
    const tabs = await task.tabs();
    const serviceTabs = tabs.filter(tab => {
      try {
        const url = new URL(tab.url);
        return url.origin === gradesOrigin
          || (url.protocol === "https:" && authHosts.includes(url.hostname));
      } catch {
        return false;
      }
    });
    const blank = tabs.length === 1 && tabs[0].url === "about:blank";
    // 新建空间的唯一初始标签是 chrome:，只在页面数也恰为 1 时接受。
    const fresh = newSpace && tabs.length === 1 && (await task.pages()).length === 1;
    // 只接手成绩自己的标签，绝不碰用户空间里的其它页面。
    let target = serviceTabs.length === 1 ? serviceTabs[0] : null;
    if (!target && !serviceTabs.length && (blank || fresh)) target = tabs[0];
    if (!target) {
      emit({ state: "grades_tab_ambiguous", space: task.spaceId, new_space: newSpace });
      return;
    }
    const page = target.label ? task.page(target.label) : await task.adopt(target.page);
    const outcome = await readGrades(page);
    if (outcome.state === "login_required") await task.handOff();
    emit({ ...outcome, entry: gradesOrigin + gradesEntry, space: task.spaceId, new_space: newSpace });
  } catch {
    emit({ state: "browser_error", space: task.spaceId, new_space: newSpace });
  }
}
try { await run(); }
catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }

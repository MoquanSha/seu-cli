// 学生第二课堂（dekt.seu.edu.cn）只读查询。
// 全部请求都在页面上下文里发，用页面自己的会话；只发查询接口，不点任何按钮、不填任何输入框、
// 不发任何写请求。列表接口的地址与筛选条件都取子页面自己的模板，不自己另造参数。

const activitiesOrigin = "https://dekt.seu.edu.cn";
const activitiesEntry = activitiesOrigin + "/zhtw/";
const activitiesSpace = "东南大学第二课堂查询";
const activitiesService = "第二课堂";

function activitiesHint(state) {
  if (state === "ctx_unverified") {
    return "第二课堂的上下文接口没有给出可用的菜单：会话可能已过期；先运行 seu-cli login --auto 再试。";
  }
  return null;
}
const activitiesCtxPath = "/zhtw/ctx";
const activitiesCampusPath = "/zhtw/index/loadXywhhd";
const activitiesLimit = 20;
// 子页面上「还没注册成志愿者」的原文标记：只做文本识别，不点它旁边的任何按钮。
const activitiesNotRegisteredMarker = "您还未注册成志愿者";

// 只读白名单：脚本里出现的列表接口只能是这三个，其余一律 endpoint_not_allowed。
const activitiesAllowedListPaths = Object.freeze([
  "/zhtw/zyz/hdzx/ajaxList",
  "/zhtw/zyz/wdhd/ajaxList",
  "/zhtw/zyz/zyzck/ajaxList",
]);

// 三个子页面：key、菜单匹配串、页面路径、列表接口。
const activitiesTargets = Object.freeze([
  { key: "activity_center", match: "/zyz/hdzx", page: "/zhtw/zyz/hdzx", list: "/zhtw/zyz/hdzx/ajaxList" },
  { key: "my_activities", match: "/zyz/wdhd", page: "/zhtw/zyz/wdhd", list: "/zhtw/zyz/wdhd/ajaxList" },
  { key: "my_hours", match: "/zyz/zyzck", page: "/zhtw/zyz/zyzck", list: "/zhtw/zyz/zyzck/ajaxList" },
]);

// 首页校园活动列表的行字段：探针在已登录会话里实测读到的键名。
const activitiesCampusFields = Object.freeze([
  "bmfs", "bmjs", "bmks", "bmrs", "dd", "ewm", "fbr", "fbrdw", "fbrxm", "fbsj", "fl", "hdjs", "hdks",
  "id", "jb", "jj", "kcynj", "kcyxy", "mc", "sfbm", "sffb", "shyj", "shzt", "tjxdth", "xn", "xq",
  "xyhd", "zbf", "zmrs",
]);

// 我的时长页只输出与学时、记录有关的字段；个人身份与联系方式只列字段名，不输出值。
const activitiesHoursFields = Object.freeze([
  "nj", "xymc", "jdxlmc", "grxjmc", "hds", "fwzsc", "cgs", "jssj",
]);
const activitiesHoursWithheld = Object.freeze([
  "xh", "xm", "sjh", "dzxx", "yyjnmc", "qtyymc", "qtjnmc",
]);

// 失败状态的优先级：越靠前越先报出来。
const activitiesFailureOrder = [
  "login_required", "origin_unverified", "ctx_unverified", "menu_unverified", "token_unverified",
  "page_unverified", "page_config_unverified", "endpoint_not_allowed", "endpoint_missing",
  "request_rejected", "request_failed", "response_unverified", "structure_unverified",
  "fields_unverified",
];

function activitiesWorst(states) {
  for (const state of activitiesFailureOrder) {
    if (states.includes(state)) return state;
  }
  return null;
}

function activitiesNotes() {
  return [
    "学时字段（fwzsc 等）单位未实测：按接口原值输出，未做任何换算。",
    "分页语义未实测：三个列表只取第一页（page=1，limit=" + activitiesLimit
      + "）；count 大于返回行数时 truncated 置 true。",
    "三个列表的筛选条件取子页面自己渲染的默认值，未附加任何筛选；参数名见各组的 query_keys。",
    "活动中心与我的活动的行结构未实测（核验会话里为空）：整行按接口原样输出，page_fields 是页面声明的列字段。",
    "我的时长页只输出学时与记录相关字段；个人身份与联系方式只列在 withheld_fields 里，不输出值。",
    "not_registered 是子页面原文标记「" + activitiesNotRegisteredMarker + "」的识别结果：出现时该页的空列表可能由此而来。",
    "首页校园活动各缩写字段的含义未实测：按原值输出。",
  ];
}

// 在页面上下文里把四个只读查询一次读完：ctx（菜单与令牌）、首页校园活动、三个子页面列表。
// 令牌只在页面里用，不出页面；ctx 里的个人信息一律不回传。
// 函数体自包含（Ego page.evaluate 不传闭包）。
async function activitiesCollect(options) {
  if (location.origin !== options.origin) {
    return { state: "origin_unverified", href_origin: location.origin };
  }
  const headers = {
    Accept: "application/json, text/javascript, */*; q=0.01",
    "X-Requested-With": "XMLHttpRequest",
  };
  const isObject = value => value !== null && typeof value === "object" && !Array.isArray(value);
  const codeOk = value => value === 0 || value === "0";
  const numberOf = value => (typeof value === "number" ? value : null);
  const has = (row, field) => isObject(row) && Object.prototype.hasOwnProperty.call(row, field);

  const read = async (path, init) => {
    let response = null;
    try { response = await fetch(path, { credentials: "include", ...init }); }
    catch { return { state: "request_failed", reason: "network" }; }
    const status = typeof response?.status === "number" ? response.status : null;
    let text = "";
    try { text = await response.text(); } catch { return { state: "request_failed", status }; }
    return { state: "replied", status, text: typeof text === "string" ? text.slice(0, 400000) : "" };
  };
  const asJson = reply => {
    if (reply.state !== "replied") {
      return { state: reply.state, status: reply.status ?? null, reason: reply.reason ?? null };
    }
    const status = reply.status;
    if (status === 401) return { state: "login_required", reason: "http_401", status };
    if (status === 404) return { state: "endpoint_missing", status };
    if (typeof status !== "number" || status < 200 || status >= 300) {
      return { state: "request_failed", status };
    }
    let payload = null;
    try { payload = JSON.parse(reply.text); } catch { return { state: "response_unverified", status }; }
    if (!isObject(payload)) return { state: "response_unverified", status };
    return { state: "json", status, payload };
  };

  // 1) ctx：菜单与每个子页面的访问令牌（令牌 = 菜单 id 的 base64，只在页面里用）。
  const ctxReply = asJson(await read(options.ctxPath, {
    method: "POST",
    headers: { ...headers, "Content-Type": "application/json" },
    body: "{}",
  }));
  if (ctxReply.state !== "json") {
    return {
      state: "ctx_unverified", reason: ctxReply.state,
      status: ctxReply.status ?? null, endpoint: options.ctxPath,
    };
  }
  const ctx = ctxReply.payload;
  if (!codeOk(ctx.code) || ctx.success !== true || typeof ctx.data !== "string") {
    return {
      state: "ctx_unverified", reason: "envelope", endpoint: options.ctxPath,
      code: ctx.code ?? null, success: ctx.success ?? null, data_kind: typeof ctx.data,
    };
  }
  let decoded = null;
  try { decoded = JSON.parse(atob(ctx.data)); } catch {
    return { state: "ctx_unverified", reason: "decode_failed", endpoint: options.ctxPath };
  }
  if (!isObject(decoded) || !Array.isArray(decoded.menus)) {
    return { state: "ctx_unverified", reason: "menus_missing", endpoint: options.ctxPath };
  }
  const menus = decoded.menus;

  // 2) 首页校园活动列表与 3) 三个子页面并发读取（保持 lists 严格按 targets 顺序）。
  const collectCampus = async () => {
    const campusReply = asJson(await read(options.campusPath, { method: "GET", headers }));
    if (campusReply.state !== "json") {
      return {
        key: "campus_activities", state: campusReply.state, endpoint: options.campusPath,
        status: campusReply.status ?? null, reason: campusReply.reason ?? null,
      };
    }
    const payload = campusReply.payload;
    const extend = payload.extend;
    const list = isObject(extend) ? extend.hdList : undefined;
    if (!codeOk(payload.code) || payload.success !== true) {
      return {
        key: "campus_activities", state: "request_rejected", endpoint: options.campusPath,
        code: payload.code ?? null, success: payload.success ?? null,
      };
    }
    if (!Array.isArray(list)) {
      return {
        key: "campus_activities", state: "structure_unverified", endpoint: options.campusPath,
        reason: "hdList_missing", keys: Object.keys(payload).sort(),
      };
    }
    if (list.some(row => !isObject(row))) {
      return {
        key: "campus_activities", state: "fields_unverified", endpoint: options.campusPath,
        reason: "row_not_object",
      };
    }
    const expected = options.campusFields;
    const missing = expected.filter(field => !list.some(row => has(row, field)));
    const rows = list.map(row => {
      const out = {};
      for (const field of expected) out[field] = has(row, field) ? row[field] : null;
      const extra = Object.keys(row).filter(field => !expected.includes(field)).sort();
      if (extra.length) out.extra_fields = extra;
      return out;
    });
    return {
      key: "campus_activities", state: "ok", endpoint: options.campusPath,
      code: payload.code, success: payload.success,
      empty: rows.length === 0, rows,
      missing_fields: missing, fields_source: "measured",
      extend_keys: isObject(extend) ? Object.keys(extend).sort() : [],
    };
  };

  const collectTarget = async target => {
    const menu = menus.find(entry => isObject(entry) && typeof entry.urlN === "string"
      && entry.urlN.includes(target.match) && typeof entry.id === "string");
    if (!menu) {
      return { key: target.key, state: "menu_unverified", reason: "menu_not_found" };
    }
    let token = null;
    try { token = btoa(menu.id); } catch { token = null; }
    if (!token || atob(token) !== menu.id) {
      return { key: target.key, state: "token_unverified", reason: "roundtrip" };
    }
    const pageReply = await read(target.page + "?.me=" + encodeURIComponent(token), {
      method: "GET", headers,
    });
    if (pageReply.state !== "replied") {
      return { key: target.key, state: "page_unverified", reason: pageReply.state };
    }
    if (pageReply.status === 401) {
      return { key: target.key, state: "login_required", reason: "http_401" };
    }
    if (typeof pageReply.status !== "number" || pageReply.status < 200 || pageReply.status >= 300) {
      return { key: target.key, state: "page_unverified", status: pageReply.status };
    }
    const html = pageReply.text;
    // 页面自己的参数默认值：字符串字面量，以及「输入框为空」的变量（空串）。
    const vars = {};
    for (const match of html.matchAll(/var\s+([A-Za-z0-9_]+)\s*=\s*(['"])([^'"]*)\2\s*;/g)) {
      vars[match[1]] = match[3];
    }
    for (const match of html.matchAll(
      /var\s+([A-Za-z0-9_]+)\s*=\s*\$\(\s*['"]#[A-Za-z0-9_]+['"]\s*\)\.val\(\)\s*\|\|\s*(['"])\2/g,
    )) {
      vars[match[1]] = "";
    }
    const template = /(?:url|_url)\s*[:=]\s*('[^']*ajaxList[^']*'(?:\s*\+\s*[^,;\n]+)*)/.exec(html);
    if (!template) {
      return { key: target.key, state: "page_config_unverified", reason: "list_url_not_found" };
    }
    let resolved = "";
    let unresolved = null;
    for (const part of template[1].split("+").map(item => item.trim()).filter(Boolean)) {
      if (/^'[^']*'$/.test(part)) { resolved += part.slice(1, -1); continue; }
      if (/^-?\d+$/.test(part)) { resolved += part; continue; }
      if (Object.prototype.hasOwnProperty.call(vars, part)) { resolved += vars[part]; continue; }
      unresolved = part;
      break;
    }
    if (unresolved !== null) {
      return {
        key: target.key, state: "page_config_unverified",
        reason: "unresolved_expression", expression: unresolved.slice(0, 80),
      };
    }
    // 模板里的地址是相对应用根目录写的：只取它的查询串，路径一律用白名单里的接口，
    // 免得相对地址解析到别的目录上去。
    const split = resolved.indexOf("?");
    const templatePath = (split < 0 ? resolved : resolved.slice(0, split)).replace(/^\.\//, "");
    const templateQuery = split < 0 ? "" : resolved.slice(split + 1);
    if (templatePath !== target.list && !target.list.endsWith("/" + templatePath)) {
      return { key: target.key, state: "endpoint_not_allowed", endpoint: templatePath.slice(0, 120) };
    }
    let listUrl = null;
    try {
      listUrl = new URL(options.origin + target.list);
      listUrl.search = templateQuery;
    } catch { listUrl = null; }
    if (!listUrl) {
      return { key: target.key, state: "page_config_unverified", reason: "url_not_parsable" };
    }
    listUrl.searchParams.set("page", "1");
    listUrl.searchParams.set("limit", String(options.limit));
    listUrl.searchParams.set(".me", token);
    if (!options.allowed.includes(listUrl.pathname)) {
      return { key: target.key, state: "endpoint_not_allowed", endpoint: listUrl.pathname };
    }
    const filters = {};
    for (const [key, value] of listUrl.searchParams.entries()) {
      if (key === ".me") continue;
      if (value.length >= 40 || /^[A-Za-z0-9+/=]{24,}$/.test(value)) continue;
      filters[key] = value;
    }
    const queryKeys = Object.keys(filters).sort();

    const listReply = asJson(await read(listUrl.pathname + listUrl.search, { method: "GET", headers }));
    if (listReply.state !== "json") {
      return {
        key: target.key, state: listReply.state, endpoint: target.list,
        status: listReply.status ?? null, reason: listReply.reason ?? null, query_keys: queryKeys,
      };
    }
    const payload = listReply.payload;
    const rows = payload.data;
    const count = numberOf(payload.count);
    const pageIndex = numberOf(payload.pageIndex);
    const pageSize = numberOf(payload.pageSize);
    const totalPages = numberOf(payload.totalPages);
    if (!codeOk(payload.code) || payload.success !== true) {
      return {
        key: target.key, state: "request_rejected", endpoint: target.list,
        code: payload.code ?? null, success: payload.success ?? null, query_keys: queryKeys,
      };
    }
    if (!Array.isArray(rows) || count === null || pageIndex === null || pageSize === null
      || totalPages === null) {
      return {
        key: target.key, state: "structure_unverified", endpoint: target.list, reason: "envelope",
        keys: Object.keys(payload).sort(), query_keys: queryKeys,
      };
    }
    if (rows.length === 0 && count !== 0) {
      return {
        key: target.key, state: "structure_unverified", endpoint: target.list,
        reason: "empty_without_zero_count", count, query_keys: queryKeys,
      };
    }
    if (rows.some(row => !isObject(row))) {
      return {
        key: target.key, state: "fields_unverified", endpoint: target.list,
        reason: "row_not_object", query_keys: queryKeys,
      };
    }
    const pageFields = [...new Set([...html.matchAll(/field\s*:\s*['"]([A-Za-z0-9_]+)['"]/g)]
      .map(match => match[1]))].sort();
    const group = {
      key: target.key, state: "ok", endpoint: target.list, page: target.page,
      code: payload.code, success: payload.success,
      count, page_index: pageIndex, page_size: pageSize, total_pages: totalPages,
      empty: rows.length === 0,
      filters, query_keys: queryKeys,
      page_fields: pageFields,
      row_keys: [...new Set(rows.flatMap(row => Object.keys(row)))].sort(),
      not_registered: html.includes(options.notRegisteredMarker),
      rows: [],
    };
    if (target.key === "my_hours") {
      const expected = options.hoursFields;
      const missing = expected.filter(field => !rows.some(row => has(row, field)));
      group.rows = rows.map(row => {
        const out = {};
        for (const field of expected) out[field] = has(row, field) ? row[field] : null;
        return out;
      });
      group.missing_fields = missing;
      group.withheld_fields = options.hoursWithheld.slice();
      group.fields_source = "page_declared";
      if (rows.length && missing.length === expected.length) group.state = "fields_unverified";
    } else {
      group.rows = rows;
      group.fields_source = "page_declared_unverified";
    }
    return group;
  };

  const [campus, lists] = await Promise.all([
    collectCampus(),
    Promise.all(options.targets.map(collectTarget)),
  ]);

  return {
    state: "ok",
    ctx: { code: ctx.code, success: true, menu_count: menus.length },
    campus_activities: campus,
    lists,
  };
}

async function activitiesPage(task, newSpace) {
  const tabs = await task.tabs();
  const serviceTabs = tabs.filter(tab => {
    try {
      const url = new URL(tab.url);
      return url.origin === activitiesOrigin || (url.protocol === "https:" && authHosts.includes(url.hostname));
    } catch {
      return false;
    }
  });
  const blank = tabs.length === 1 && tabs[0].url === "about:blank";
  const fresh = newSpace && tabs.length === 1 && (await task.pages()).length === 1;
  let target = serviceTabs.length === 1 ? serviceTabs[0] : null;
  if (!target && !serviceTabs.length && (blank || fresh)) target = tabs[0];
  if (!target) {
    return { state: "activities_tab_ambiguous", tabs: tabs.length, service_tabs: serviceTabs.length };
  }
  const page = target.label ? task.page(target.label) : await task.adopt(target.page);
  return { state: "ok", page };
}

function activitiesFailureOf(group) {
  if (!group || group.state === "ok") return null;
  return {
    group: group.key ?? null,
    state: group.state,
    endpoint: group.endpoint ?? null,
    reason: group.reason ?? null,
    status: group.status ?? null,
    code: group.code ?? null,
  };
}

// 第一次进这个站点时，ctx 接口会先回一份空菜单（实测新空间第一次 menu_count 为 0，
// 三个列表全报 menu_not_found，再跑一次就有 47 项）。菜单为空时隔一会儿重读，最多三次；
// 一直为空就照原样报，不把「空菜单」猜成别的。
const activitiesMenuRetries = 2;
const activitiesMenuPause = typeof input?.menu_pause === "number" ? input.menu_pause : 1500;
async function activitiesCollectSettled(page, options) {
  let collected = null;
  for (let attempt = 0; attempt <= activitiesMenuRetries; attempt += 1) {
    if (attempt) await new Promise(resolve => setTimeout(resolve, activitiesMenuPause));
    collected = await page.evaluate(activitiesCollect, options).catch(() => null);
    if (collected?.state !== "ok" || collected.ctx?.menu_count !== 0) break;
  }
  return collected;
}

async function run() {
  const lookup = await lookupTask(activitiesSpace, "activities_space_missing");
  if (!lookup) return;
  const { task, newSpace } = lookup;
  try {
    const picked = await activitiesPage(task, newSpace);
    if (picked.state !== "ok") {
      emit({ ...picked, space: task.spaceId, new_space: newSpace });
      return;
    }
    if (await open(picked.page, activitiesEntry)) {
      await task.handOff();
      emit({
        state: "login_required", entry: activitiesEntry,
        space: task.spaceId, new_space: newSpace,
      });
      return;
    }
    const collected = await activitiesCollectSettled(picked.page, {
      origin: activitiesOrigin,
      ctxPath: activitiesCtxPath,
      campusPath: activitiesCampusPath,
      targets: activitiesTargets,
      allowed: activitiesAllowedListPaths,
      limit: activitiesLimit,
      campusFields: activitiesCampusFields,
      hoursFields: activitiesHoursFields,
      hoursWithheld: activitiesHoursWithheld,
      notRegisteredMarker: activitiesNotRegisteredMarker,
    });
    if (!collected) {
      emit({
        state: "browser_error", entry: activitiesEntry,
        space: task.spaceId, new_space: newSpace,
      });
      return;
    }
    if (collected.state !== "ok") {
      emit({
        ...collected, service: activitiesService, entry: activitiesEntry,
        hint: activitiesHint(collected.state),
        space: task.spaceId, new_space: newSpace,
      });
      return;
    }
    const groups = [collected.campus_activities, ...collected.lists];
    const failures = groups.map(activitiesFailureOf).filter(Boolean);
    const truncated = collected.lists.some(list => list.state === "ok" && list.count > list.rows.length);
    const state = activitiesWorst(failures.map(failure => failure.state)) ?? (truncated ? "partial" : "ok");
    if (state === "login_required") await task.handOff();
    emit({
      state,
      service: activitiesService,
      entry: activitiesEntry,
      ctx: collected.ctx,
      campus_activities: collected.campus_activities,
      lists: collected.lists,
      failures,
      truncated,
      amount_unit: "unverified",
      pagination_semantics: "unverified",
      notes: activitiesNotes(),
      space: task.spaceId,
      new_space: newSpace,
    });
  } catch {
    emit({ state: "browser_error", entry: activitiesEntry, space: task.spaceId, new_space: newSpace });
  }
}
try { await run(); }
catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }

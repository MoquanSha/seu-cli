// 财务处缴费平台只读查询：只发白名单里的查询接口，不提交任何表单、不下载票据。
// 全部请求都在页面上下文里发，用页面自己的 token（localStorage 的 user-store.token），
// 明文 JSON + Authorization: Bearer + credentials:"include"（实测被服务端接受）。

const financeOrigin = "https://caiwuchu.seu.edu.cn";
const financeEntry = financeOrigin + "/";
const financeBasePath = "/payment";
const financeSpace = "东南大学财务处缴费查询";
const financeStoreKey = "user-store";
const financeTokenField = "token";
// 平台暂停服务的标记；触发条件未实测，这里只做文本标记识别。
const financeSuspendMarker = "PAY_STOP_SIGN";
const financeWideStart = "2000-01-01";
// 单次命令最多处理多少条 billFeeList / sysId 记录（每条会再发 1~2 个查询请求）。
const financeMaxItems = 20;

// 只读白名单：名字 → 路径。脚本里不出现白名单之外的任何接口路径。
const financeEndpoints = Object.freeze({
  getUser: "/query/getUser",
  sysId: "/query/sysId",
  userfee: "/query/userfee",
  billFeeList: "/query/billFeeList",
  billList: "/query/billList",
  ticket: "/query/ticket",
});
const financeAllowedPaths = Object.freeze(Object.values(financeEndpoints));

// 各接口的行字段。measured=true 的是探针在已登录空间里实测读到的字段；
// measured=false 的只有页面可见字段，尚未实测，缺字段不算结构错误。
const financeFields = Object.freeze({
  sysId: ["sysId", "sysName", "count", "payamt"],
  userfee: ["feeamt", "paidamt", "feeord", "feeitemdeford", "isconstant", "single", "maxcnt", "count", "payamt", "jamt", "tamt"],
  billFeeList: ["feeamt", "paidamt", "jamt", "tamt", "tkamt", "feeitemname", "feeord", "feeitemdeford", "selfhelp_apply_tk"],
  billList: ["billNo", "billOrd", "paidAmt", "payStyle", "bankName", "payDate", "kpstatus", "operation"],
  ticket: ["tno", "typeName", "taxTicketType", "tkTitle", "ticketAmt", "billno", "feeitemName", "tkDate", "pdfUrl", "used"],
});
const financeMeasured = Object.freeze({
  getUser: true, sysId: true, billFeeList: true, ticket: true, billList: false, userfee: false,
});
// 用途未实测、可能带访问凭据的字段：只列名字，不输出值。
const financeWithheld = Object.freeze({ ticket: ["key", "fid"] });

// 失败状态的优先级：越靠前越先报出来。
const financeFailureOrder = [
  "login_required", "service_suspended", "token_unverified", "endpoint_missing", "endpoint_not_allowed",
  "origin_unverified", "request_rejected", "request_failed", "response_unverified",
  "structure_unverified", "fields_unverified",
];

const financeSleep = () => new Promise(resolve => setTimeout(resolve, 250));

async function mapLimit(items, limit, fn) {
  const results = new Array(items.length);
  let next = 0;
  const workerCount = Math.min(limit, items.length);
  const workers = Array.from({ length: workerCount }, async () => {
    while (next < items.length) {
      const idx = next++;
      results[idx] = await fn(items[idx], idx);
    }
  });
  await Promise.all(workers);
  return results;
}

function financeWorst(states) {
  for (const state of financeFailureOrder) {
    if (states.includes(state)) return state;
  }
  return null;
}

function financeNotes(command) {
  const notes = [
    "金额字段（feeamt/paidamt/payamt/jamt/tamt/tkamt/ticketAmt）单位未实测：按接口原值输出，未做任何换算。",
    "kpstatus 的完整枚举、operation 何时等于「电子票据」未实测：按原值输出。",
    "分页上限、search 匹配字段、startdate/enddate 的格式未实测：pageSize 实测只验证过 5。",
    "PAY_STOP_SIGN 暂停服务判定只做文本标记识别，触发条件未实测。",
  ];
  if (command === "bills") {
    notes.push("billList 在 {pageNum,pageSize,search} 下实测返回 0 行：已按 billFeeList 的 feeord/feeitemdeford 重试，"
      + "仍为空时再加日期范围，全部尝试参数都记录在 attempts 里。");
  }
  if (command === "invoices") {
    notes.push("pdfUrl 是永久链接还是短时效签名未验证：只输出链接，不下载、不落盘。");
    notes.push("票据的 key 与 fid 用途未实测（可能是访问凭据）：只列字段名，不输出值。");
  }
  return notes;
}

// 读页面里的 token 状态；只回状态与 store 的键名，绝不回 token 本身。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function financeTokenView({ origin, storeKey, tokenField }) {
  if (location.origin !== origin) return { origin_ok: false, href_origin: location.origin };
  let raw = null;
  try { raw = localStorage.getItem(storeKey); } catch { return { origin_ok: true, store: "unreadable" }; }
  if (raw === null) return { origin_ok: true, store: "missing" };
  let parsed = null;
  try { parsed = JSON.parse(raw); } catch { return { origin_ok: true, store: "unparsable" }; }
  if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
    return { origin_ok: true, store: "unparsable" };
  }
  const keys = Object.keys(parsed).sort();
  const token = parsed[tokenField];
  if (typeof token !== "string" || token.trim() === "") {
    return { origin_ok: true, store: "ok", token: false, keys };
  }
  return { origin_ok: true, store: "ok", token: true, keys };
}

// 页面文本里有没有暂停服务标记；只回布尔值，不回任何文本。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function financeSuspendView({ origin, marker }) {
  if (location.origin !== origin) return { origin_ok: false };
  let text = "";
  try { text = document.body ? String(document.body.innerText ?? "") : ""; } catch { text = ""; }
  return { origin_ok: true, suspended: text.includes(marker) };
}

// 发一次白名单请求。token 在页面里读，不出页面；路径不在白名单里直接拒绝。
// 函数体自包含（Ego page.evaluate 不传闭包）。
async function financeCall({ origin, basePath, path, allowed, body, storeKey, tokenField }) {
  if (location.origin !== origin) return { state: "origin_unverified", href_origin: location.origin };
  if (!Array.isArray(allowed) || !allowed.includes(path)) return { state: "endpoint_not_allowed", path };
  let raw = null;
  try { raw = localStorage.getItem(storeKey); } catch { return { state: "token_unverified", reason: "store_unreadable" }; }
  if (raw === null) return { state: "login_required", reason: "store_missing" };
  let parsed = null;
  try { parsed = JSON.parse(raw); } catch { return { state: "token_unverified", reason: "store_unparsable" }; }
  const token = parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed[tokenField] : null;
  if (typeof token !== "string" || token.trim() === "") {
    return { state: "token_unverified", reason: "token_field_missing" };
  }
  let response = null;
  try {
    response = await fetch(basePath + path, {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json", Authorization: "Bearer " + token },
      body: JSON.stringify(body ?? {}),
    });
  } catch {
    return { state: "request_failed", reason: "network" };
  }
  const status = typeof response?.status === "number" ? response.status : null;
  let text = "";
  try { text = await response.text(); } catch { return { state: "request_failed", status }; }
  return { state: "replied", status, text: typeof text === "string" ? text.slice(0, 200000) : "" };
}

// 把一次原始应答归类成明确状态；结构对不上就报出来，绝不把空列表当成功。
function financeInterpret(call, path) {
  const base = { endpoint: path };
  if (!call || call.state !== "replied") return { ...base, ...(call ?? { state: "request_failed", reason: "no_reply" }) };
  const status = call.status;
  if (status === 401) return { ...base, state: "login_required", reason: "http_401" };
  if (status === 404) return { ...base, state: "endpoint_missing", status };
  if (typeof status !== "number" || status < 200 || status >= 300) {
    return { ...base, state: "request_failed", status };
  }
  const text = call.text;
  if (text.includes(financeSuspendMarker)) {
    return { ...base, state: "service_suspended", basis: "response_marker", status };
  }
  let payload = null;
  try { payload = JSON.parse(text); } catch { return { ...base, state: "response_unverified", status }; }
  if (payload === null || typeof payload !== "object" || Array.isArray(payload)) {
    return { ...base, state: "response_unverified", status };
  }
  const keys = Object.keys(payload).sort();
  const code = payload.code;
  const msg = typeof payload.msg === "string" ? payload.msg.slice(0, 200) : null;
  if (code === 401 || code === "401") return { ...base, state: "login_required", reason: "code_401", code, msg };
  if (code === 404 || code === "404") return { ...base, state: "endpoint_missing", code, msg };
  if (!(code === 200 || code === "200")) {
    return { ...base, state: "request_rejected", code: code ?? null, msg };
  }
  // 列表型信封：{code, count, msg, rows, total}（实测）。
  if (Array.isArray(payload.rows)) {
    const count = typeof payload.count === "number" ? payload.count : null;
    const total = typeof payload.total === "number" ? payload.total : null;
    if (!payload.rows.length && !(count === 0 && total === 0)) {
      return { ...base, state: "structure_unverified", reason: "empty_without_zero_counters", keys };
    }
    return { ...base, state: "ok", kind: "list", envelope: "rows", code, msg, count, total, raw_rows: payload.rows };
  }
  // 对象型信封：{msg, code, data}（实测）。
  if (payload.data !== undefined && payload.data !== null
    && typeof payload.data === "object" && !Array.isArray(payload.data)) {
    return { ...base, state: "ok", kind: "object", envelope: "data", code, msg, data: payload.data };
  }
  return { ...base, state: "structure_unverified", reason: "unknown_envelope", keys };
}

const financeHas = (row, field) => row !== null && typeof row === "object" && !Array.isArray(row)
  && Object.prototype.hasOwnProperty.call(row, field);

// 只输出预期字段的原值；未实测的字段（key/fid）只列名字。
function financeShapeRows(rows, name) {
  const expected = financeFields[name] ?? [];
  const withheld = financeWithheld[name] ?? [];
  if (rows.some(row => row === null || typeof row !== "object" || Array.isArray(row))) {
    return { state: "structure_unverified", reason: "row_not_object" };
  }
  const missing = expected.filter(field => !rows.some(row => financeHas(row, field)));
  const shaped = rows.map(row => {
    const out = {};
    for (const field of expected) out[field] = financeHas(row, field) ? row[field] : null;
    const extra = Object.keys(row).filter(field => !expected.includes(field) && !withheld.includes(field)).sort();
    if (extra.length) out.extra_fields = extra;
    return out;
  });
  const measured = financeMeasured[name] === true;
  if (measured && rows.length && missing.length) {
    return { state: "fields_unverified", rows: shaped, missing_fields: missing };
  }
  return {
    state: "ok",
    rows: shaped,
    missing_fields: missing,
    withheld_fields: withheld.slice(),
    fields_source: measured ? "measured" : "page_visible_unverified",
  };
}

function financeListGroup(reply, name, sent) {
  if (reply.state !== "ok") return reply;
  if (reply.kind !== "list") {
    return {
      state: "structure_unverified", endpoint: reply.endpoint,
      reason: "expected_list_envelope", envelope: reply.envelope ?? null,
    };
  }
  const shaped = financeShapeRows(reply.raw_rows, name);
  if (shaped.state !== "ok") {
    return {
      state: shaped.state, endpoint: reply.endpoint, reason: shaped.reason ?? null,
      missing_fields: shaped.missing_fields ?? [],
    };
  }
  return {
    state: "ok",
    endpoint: reply.endpoint,
    code: reply.code,
    msg: reply.msg,
    envelope: reply.envelope,
    page_num: sent?.pageNum ?? null,
    page_size: sent?.pageSize ?? null,
    count: reply.count,
    total: reply.total,
    pagination_semantics: "unverified",
    empty: reply.raw_rows.length === 0,
    rows: shaped.rows,
    missing_fields: shaped.missing_fields,
    withheld_fields: shaped.withheld_fields,
    fields_source: shaped.fields_source,
  };
}

// userfee 的信封形态未实测：列表型与对象型都接受，其余一律结构未核验。
function financeDetailGroup(reply, name) {
  if (reply.state !== "ok") return reply;
  const raw = reply.kind === "list" ? reply.raw_rows : reply.kind === "object" ? [reply.data] : null;
  if (raw === null) {
    return {
      state: "structure_unverified", endpoint: reply.endpoint,
      reason: "expected_list_or_object_envelope", envelope: reply.envelope ?? null,
    };
  }
  const shaped = financeShapeRows(raw, name);
  if (shaped.state !== "ok") {
    return {
      state: shaped.state, endpoint: reply.endpoint, reason: shaped.reason ?? null,
      missing_fields: shaped.missing_fields ?? [],
    };
  }
  return {
    state: "ok",
    endpoint: reply.endpoint,
    code: reply.code,
    msg: reply.msg,
    envelope: reply.envelope,
    count: reply.count ?? null,
    total: reply.total ?? null,
    pagination_semantics: "unverified",
    empty: raw.length === 0,
    rows: shaped.rows,
    missing_fields: shaped.missing_fields,
    withheld_fields: shaped.withheld_fields,
    fields_source: shaped.fields_source,
  };
}

// getUser 只用来判定登录是否成功：字段值一律不进结果。
function financeLoginCheck(reply) {
  const check = { endpoint: reply.endpoint, state: reply.state };
  if (reply.state === "ok") {
    check.code = reply.code;
    if (reply.kind !== "object") check.state = "structure_unverified";
  }
  if (reply.reason) check.reason = reply.reason;
  if (reply.status !== undefined) check.status = reply.status;
  if (reply.code !== undefined && check.code === undefined) check.code = reply.code;
  if (reply.msg) check.msg = reply.msg;
  return check;
}

async function financeQuery(page, name, body) {
  const path = financeEndpoints[name];
  if (!path) return { state: "endpoint_not_allowed", endpoint: String(name) };
  const call = await page.evaluate(financeCall, {
    origin: financeOrigin, basePath: financeBasePath, path, allowed: financeAllowedPaths,
    body, storeKey: financeStoreKey, tokenField: financeTokenField,
  }).catch(() => null);
  return financeInterpret(call, path);
}

// 落地页可能是 #/notice，所以「已登录」只看 token，不看地址。
async function financeReady(page, timeout = 20000) {
  const tokenOptions = { origin: financeOrigin, storeKey: financeStoreKey, tokenField: financeTokenField };
  const first = await page.evaluate(financeTokenView, tokenOptions).catch(() => null);
  if (!first || !first.origin_ok || first.store !== "ok" || !first.token) {
    if (await open(page, financeEntry)) return { state: "login_required", reason: "signon_page" };
  } else if (await atLogin(page)) {
    return { state: "login_required", reason: "signon_page" };
  }
  const deadline = Date.now() + timeout;
  let last = first;
  while (Date.now() < deadline) {
    const view = await page.evaluate(financeTokenView, tokenOptions).catch(() => null);
    if (view) {
      last = view;
      if (view.origin_ok) {
        if (view.store === "ok" && view.token) return { state: "ok", view };
        if (view.store === "unparsable") return { state: "token_unverified", reason: "store_unparsable" };
        if (view.store === "unreadable") return { state: "token_unverified", reason: "store_unreadable" };
      }
    }
    if (await atLogin(page)) return { state: "login_required", reason: "signon_page" };
    await financeSleep();
  }
  if (last && last.origin_ok && last.store === "missing") return { state: "login_required", reason: "store_missing" };
  if (last && last.origin_ok && last.store === "ok" && !last.token) {
    return { state: "token_unverified", reason: "token_field_missing", store_keys: last.keys ?? [] };
  }
  return { state: "unverified", reason: "token_not_seen", origin: last?.href_origin ?? null };
}

async function financePage(task, newSpace) {
  const tabs = await task.tabs();
  const serviceTabs = tabs.filter(tab => {
    try {
      const url = new URL(tab.url);
      return url.origin === financeOrigin || (url.protocol === "https:" && authHosts.includes(url.hostname));
    } catch {
      return false;
    }
  });
  const blank = tabs.length === 1 && tabs[0].url === "about:blank";
  const fresh = newSpace && tabs.length === 1 && (await task.pages()).length === 1;
  let target = serviceTabs.length === 1 ? serviceTabs[0] : null;
  if (!target && !serviceTabs.length && (blank || fresh)) target = tabs[0];
  if (!target) {
    return { state: "finance_tab_ambiguous", tabs: tabs.length, service_tabs: serviceTabs.length };
  }
  const page = target.label ? task.page(target.label) : await task.adopt(target.page);
  return { state: "ok", page };
}

async function financePaidRecords(page, items, sent, options) {
  if (items.state !== "ok") {
    return { state: items.state, endpoint: items.endpoint, reason: items.reason ?? null, records: [], truncated: false };
  }
  // 没有任何缴费项目时，billList 没有 feeord/feeitemdeford 可用：
  // 仍然按实测过的裸参数查一次并记下尝试，不能什么都不问就报成功。
  if (!items.rows.length) {
    const reply = await financeQuery(page, "billList", sent);
    const attempt = {
      params: {
        pageNum: sent.pageNum, pageSize: sent.pageSize, search: sent.search,
        feeord: null, feeitemdeford: null, startdate: null, enddate: null,
      },
      state: reply.state,
      code: reply.code ?? null,
      rows: Array.isArray(reply.raw_rows) ? reply.raw_rows.length : null,
    };
    const group = reply.state === "ok"
      ? financeListGroup(reply, "billList", sent)
      : { state: reply.state, endpoint: reply.endpoint, reason: reply.reason ?? null };
    return {
      state: group.state,
      endpoint: financeEndpoints.billList,
      records: [],
      fallback: { ...group, attempts: [attempt] },
      truncated: false,
      unprocessed_items: 0,
      empty: group.state === "ok" && group.empty === true,
    };
  }
  const processed = items.rows.slice(0, financeMaxItems);
  const records = await mapLimit(processed, 4, async row => {
    const feeord = row.feeord ?? null;
    const feeitemdeford = row.feeitemdeford ?? null;
    const attempts = [];
    let group = null;
    const dateSets = [{}];
    dateSets.push({
      startdate: options.from ?? financeWideStart,
      enddate: options.to ?? options.today,
    });
    for (const dates of dateSets) {
      const body = { ...sent, feeord, feeitemdeford, ...dates };
      const reply = await financeQuery(page, "billList", body);
      attempts.push({
        params: {
          pageNum: sent.pageNum, pageSize: sent.pageSize, search: sent.search,
          feeord, feeitemdeford, startdate: dates.startdate ?? null, enddate: dates.enddate ?? null,
        },
        state: reply.state,
        code: reply.code ?? null,
        rows: Array.isArray(reply.raw_rows) ? reply.raw_rows.length : null,
      });
      if (reply.state !== "ok") {
        group = { state: reply.state, endpoint: reply.endpoint, reason: reply.reason ?? null };
        break;
      }
      const shaped = financeListGroup(reply, "billList", body);
      group = shaped;
      if (shaped.state !== "ok" || shaped.rows.length) break;
    }
    return {
      feeord,
      feeitemdeford,
      feeitemname: row.feeitemname ?? null,
      ...group,
      attempts,
    };
  });
  const states = records.map(record => record.state);
  const worst = financeWorst(states);
  return {
    state: worst ?? "ok",
    endpoint: financeEndpoints.billList,
    records,
    fallback: null,
    truncated: items.rows.length > processed.length,
    unprocessed_items: items.rows.length - processed.length,
    empty: records.length > 0 && records.every(record => record.state === "ok" && record.empty === true),
  };
}

async function financeDueDetails(page, departments, options) {
  if (departments.state !== "ok") {
    return { state: departments.state, endpoint: departments.endpoint, reason: departments.reason ?? null, details: [] };
  }
  const processed = departments.rows.slice(0, financeMaxItems);
  const details = await mapLimit(processed, 4, async row => {
    const sysId = row.sysId ?? null;
    const reply = await financeQuery(page, "userfee", { sysId });
    return { sysId, sysName: row.sysName ?? null, ...financeDetailGroup(reply, "userfee") };
  });
  const worst = financeWorst(details.map(detail => detail.state));
  return {
    state: worst ?? "ok",
    endpoint: financeEndpoints.userfee,
    details,
    truncated: departments.rows.length > processed.length,
    unprocessed_items: departments.rows.length - processed.length,
  };
}

async function financeBills(page, options) {
  const sent = { pageNum: options.page, pageSize: options.pageSize, search: options.search };
  const login = financeLoginCheck(await financeQuery(page, "getUser", {}));
  if (login.state !== "ok") return { state: login.state, login_check: login };

  const [sysIdReply, billFeeListReply] = await Promise.all([
    financeQuery(page, "sysId", sent),
    financeQuery(page, "billFeeList", sent),
  ]);
  const departments = financeListGroup(sysIdReply, "sysId", sent);
  const items = financeListGroup(billFeeListReply, "billFeeList", sent);
  const details = options.dueDetail
    ? await financeDueDetails(page, departments, options)
    : { state: "skipped", endpoint: financeEndpoints.userfee, details: [], truncated: false };
  const paid = await financePaidRecords(page, items, sent, options);

  const failures = [
    { group: "due.departments", ...financeFailureOf(departments) },
    { group: "paid.items", ...financeFailureOf(items) },
    { group: "paid.records", ...financeFailureOf(paid) },
  ];
  if (options.dueDetail) failures.push({ group: "due.details", ...financeFailureOf(details) });
  const worst = financeWorst(failures.map(failure => failure.state).filter(Boolean));
  const truncated = paid.truncated === true || details.truncated === true;
  let state = "ok";
  if (worst) state = worst;
  else if (truncated) state = "partial";
  else if (paid.empty === true) state = "no_paid_records";

  return {
    state,
    login_check: login,
    due: {
      state: departments.state === "ok"
        ? (details.state === "ok" || details.state === "skipped" ? "ok" : details.state)
        : departments.state,
      departments,
      details: details.details ?? [],
      details_state: details.state,
      details_endpoint: details.endpoint ?? null,
      truncated: details.truncated === true,
      unprocessed_items: details.unprocessed_items ?? 0,
    },
    paid: {
      state: paid.state,
      items,
      records: paid.records,
      fallback: paid.fallback ?? null,
      truncated: paid.truncated,
      unprocessed_items: paid.unprocessed_items,
    },
    failures: failures.filter(failure => failure.state),
    amount_unit: "unverified",
    pagination_semantics: "unverified",
    notes: financeNotes("bills"),
  };
}

function financeFailureOf(group) {
  if (!group || group.state === "ok" || group.state === "skipped") return { state: null };
  return {
    state: group.state,
    endpoint: group.endpoint ?? null,
    reason: group.reason ?? null,
    status: group.status ?? null,
    code: group.code ?? null,
  };
}

async function financeInvoices(page, options) {
  const login = financeLoginCheck(await financeQuery(page, "getUser", {}));
  if (login.state !== "ok") return { state: login.state, login_check: login };

  const sent = { pageNum: options.page, pageSize: options.pageSize, search: options.search };
  if (options.from) sent.startdate = options.from;
  if (options.to) sent.enddate = options.to;
  const tickets = financeListGroup(await financeQuery(page, "ticket", sent), "ticket", sent);
  if (tickets.state !== "ok") {
    return {
      state: tickets.state,
      login_check: login,
      tickets,
      failures: [{ group: "tickets", ...financeFailureOf(tickets) }],
      notes: financeNotes("invoices"),
    };
  }
  const rows = tickets.rows.map(row => ({
    ...row,
    pdf_available: typeof row.pdfUrl === "string" && row.pdfUrl !== "",
    invoice_state: typeof row.pdfUrl === "string" && row.pdfUrl !== "" ? "pdf_available" : "pdf_missing",
  }));
  return {
    state: tickets.empty ? "no_invoices" : "ok",
    login_check: login,
    tickets: { ...tickets, rows },
    invoice_status_basis: "pdfUrl 是否存在；kpstatus 枚举未实测，见 finance bills 的已缴记录",
    amount_unit: "unverified",
    pagination_semantics: "unverified",
    notes: financeNotes("invoices"),
  };
}

async function run() {
  const command = input.command === "bills" || input.command === "invoices" ? input.command : null;
  if (!command) {
    emit({ state: "unknown_command", space: input.space ?? null, new_space: false });
    return;
  }
  const lookup = await lookupTask(financeSpace, "finance_space_missing");
  if (!lookup) return;
  const { task, newSpace } = lookup;
  try {
    const picked = await financePage(task, newSpace);
    if (picked.state !== "ok") {
      emit({ command, ...picked, space: task.spaceId, new_space: newSpace });
      return;
    }
    const ready = await financeReady(picked.page);
    if (ready.state !== "ok") {
      if (ready.state === "login_required") await task.handOff();
      emit({ command, entry: financeEntry, ...ready, space: task.spaceId, new_space: newSpace });
      return;
    }
    const suspend = await picked.page.evaluate(financeSuspendView, {
      origin: financeOrigin, marker: financeSuspendMarker,
    }).catch(() => null);
    if (suspend?.origin_ok && suspend.suspended) {
      emit({
        command, entry: financeEntry, state: "service_suspended", basis: "page_marker",
        space: task.spaceId, new_space: newSpace,
      });
      return;
    }
    const options = {
      page: input.page ?? 1,
      pageSize: input.page_size ?? 5,
      search: input.search ?? "",
      from: input.from ?? null,
      to: input.to ?? null,
      today: input.today ?? null,
      dueDetail: input.due_detail === true,
    };
    const outcome = command === "bills"
      ? await financeBills(picked.page, options)
      : await financeInvoices(picked.page, options);
    if (outcome.state === "login_required") await task.handOff();
    emit({
      command,
      entry: financeEntry,
      token: { store: ready.view.store, source: financeStoreKey + "." + financeTokenField },
      ...outcome,
      space: task.spaceId,
      new_space: newSpace,
    });
  } catch {
    emit({ state: "browser_error", command, space: task.spaceId, new_space: newSpace });
  }
}
try { await run(); }
catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }

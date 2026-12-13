// 体育场馆预约系统（dndxyyg.seu.edu.cn/yy-sys）只读查询。
// 只发页面自己的 GraphQL 查询（/bus/graphql/apps_yy_sys），不提交任何表单、不点任何按钮、
// 不发任何 mutation、不下载文件。请求都在页面上下文里发：Authorization: Bearer 用页面自己的
// OIDC access_token（localStorage 的 oidc.user:*），credentials:"include"；绝不自己登录、绝不读凭据文件。
//
// 实测口径（2026-12）：
//   findAppointmentInformationAllForMobile  我的预约（页面「我的预约 → 已预约」页签自己的筛选）
//   findResourcesAllByAccount               本账号可预约的资源列表（页面 /pc/appointment 自己发的查询）
//   findResourcesTimeSlotByResourcesIdAndDate  某资源某天的时段与可约数量（date 是 Date 标量，实测只接受毫秒时间戳）
//   变量名、参数名与请求头全部照抄页面自己的请求；选择集只保留回执需要的字段，不取人名、手机号、邮箱、流水号。

const sportsOrigin = "https://dndxyyg.seu.edu.cn";
const sportsEntry = sportsOrigin + "/yy-sys/pc/home";
const sportsRoutePrefix = "/yy-sys/pc";
const sportsEndpoint = "/bus/graphql/apps_yy_sys";
const sportsStorePrefix = "oidc.user:";
const sportsSpace = "东南大学体育场馆预约";
const sportsService = "体育场馆预约";
const sportsClock = /^([01]\d|2[0-3]):[0-5]\d$/;
// 页面「已预约」页签自己发的 audit_status 筛选；「待办预约」页签发的是 ["1","9"]。
const sportsBookedAuditStatus = ["-1", "0", "2", "3", "4", "5", "9"];
const sportsUpdateAppointmentState = "0";
const sportsZoneOffsetMinutes = 480;
// 服务端返回的资源名可能带前导或尾随空格（实测「 九龙湖游泳馆」）。匹配前两侧都规范化：
// 裁掉两端空白，并把内部连续空白折叠成一个空格；否则裁剪过输入的调用方永远匹配不上。
// 回执里的 resource 仍然给服务端原名，resource_query 保留调用方的输入。
function sportsMatchKey(value) {
  return String(value ?? "").replace(/\s+/g, " ").trim();
}

const sportsNotes = [
  "预约记录只输出资源、日期、时段与状态原值；预约人、手机号、邮箱、部门、流水号、事由一律不输出。",
  "state / appointment_state / audit_status / appointment_category 按接口原值输出，枚举含义未实测。",
  "appointment_date 与 sign_in_time 是毫秒时间戳；appointment_date_text 按 UTC+8 换算成日期，换算口径未与服务端核对。",
  "时段查询的 date 是 GraphQL Date 标量，实测只接受毫秒时间戳（ISO 字符串会被判为空）：按所查日期的 UTC+8 正午发送，",
  "这样无论服务端按 UTC 还是按 UTC+8 取日期都落在同一天；服务端取日期的口径未实测。",
  "实测 5 个资源在今天、明天、一周后与 2020-01-01 返回的时段与 canAppointmentNumber 完全一致：",
  "该接口对这些资源不随日期变化，所以本命令输出的是资源的时段定义与服务端给出的可约数量原值，是否随日期变化未实测。",
  "canAppointmentNumber 与 canAppointmentNumberDesc 按原值输出，两者的口径与单位未实测。",
  "分页只实测过 first=10、offset=0/10；totalCount 与 pageInfo 的游标未实测。",
];

const sportsAppointmentDoc = `query findAppointmentInformationAllForMobile($first: Int, $offset: Int, $after: String, $filter: AppointmentInformationFilterMap, $appointmentDate: [String], $only_flow: String, $updateAppointmentState: String) {
  findAppointmentInformationAllForMobile(first: $first, offset: $offset, after: $after, filter: $filter, appointmentDate: $appointmentDate, only_flow: $only_flow, updateAppointmentState: $updateAppointmentState) {
    edges {
      node {
        id
        resources_id
        resources_name
        resources_type_name
        appointment_date
        start_time
        end_time
        state
        appointment_state
        audit_status
        need_sign_in
        sign_in_time
        person_times
        appointment_category
        theme
      }
      cursor
    }
    pageInfo {
      endCursor
      startCursor
    }
    totalCount
  }
}`;

const sportsResourcesDoc = `query findResourcesAllByAccount($first: Int, $offset: Int, $typeId: String, $typeName: String, $resourceName: String, $bookDate: String, $bookStartTime: String, $bookEndTime: String, $item_name: [String], $is_cyclicity: String, $cyclicity_start_date: String, $cyclicity_end_date: String, $cyclicity_start_time: String, $cyclicity_end_time: String, $cyclicity_strategy: String, $cyclicity_weekList: [String], $cyclicity_dayList: [String], $order_by: String, $cur_language: String, $filter: ResourcesFilterMap) {
  findResourcesAllByAccount(first: $first, offset: $offset, typeId: $typeId, typeName: $typeName, resourceName: $resourceName, bookDate: $bookDate, bookStartTime: $bookStartTime, bookEndTime: $bookEndTime, item_name: $item_name, is_cyclicity: $is_cyclicity, cyclicity_start_date: $cyclicity_start_date, cyclicity_end_date: $cyclicity_end_date, cyclicity_start_time: $cyclicity_start_time, cyclicity_end_time: $cyclicity_end_time, cyclicity_strategy: $cyclicity_strategy, cyclicity_weekList: $cyclicity_weekList, cyclicity_dayList: $cyclicity_dayList, order_by: $order_by, cur_language: $cur_language, filter: $filter) {
    id
    resources_type_id
    resources_type_name
    resources_number
    resources_name
    resources_name_en
    state
    del
    capacity
    capacity_string
    capacity_field_type
    campus_code
    campus_name
    building_code
    building_name
    floor_code
    floor_name
    admin_dept
    admin_dept_name
    can_location
    available_number
    appointment_date_rule
    time_slot_rule
    reservable_status
  }
}`;

const sportsSlotsDoc = `query findResourcesTimeSlotByResourcesIdAndDate($resourcesId: String!, $date: Date!) {
  findResourcesTimeSlotByResourcesIdAndDate(resourcesId: $resourcesId, date: $date) {
    id
    resources_id
    kssj
    jssj
    order
    del
    create_time
    canAppointmentNumberDesc
    canAppointmentNumberDesc_en
    canAppointmentNumber
  }
}`;

function sportsText(value) {
  return typeof value === "string" && value.trim() !== "";
}

// 发一次页面自己的 GraphQL 查询。函数体自包含（Ego page.evaluate 不传闭包）。
// 只回状态、HTTP 码、errors 的脱敏文本与 data；access_token 与 account 都不出页面。
async function sportsCall({ origin, routePrefix, endpoint, storePrefix, operationName, query, variables, accountPaths }) {
  if (location.origin !== origin) return { state: "origin_unverified", href_origin: location.origin };
  if (!location.pathname.startsWith(routePrefix)) {
    return { state: "route_unverified", href_path: location.pathname };
  }
  let token = null;
  let account = null;
  try {
    for (const key of Object.keys(localStorage)) {
      if (!key.startsWith(storePrefix)) continue;
      const parsed = JSON.parse(localStorage.getItem(key));
      if (parsed && typeof parsed.access_token === "string" && parsed.access_token.trim() !== ""
        && parsed.profile && typeof parsed.profile === "object" && typeof parsed.profile.account === "string"
        && parsed.profile.account.trim() !== "") {
        token = parsed.access_token;
        account = parsed.profile.account;
        break;
      }
    }
  } catch {
    return { state: "session_unverified", reason: "store_unreadable" };
  }
  if (!token || !account) return { state: "session_unverified", reason: "store_missing" };
  const payload = JSON.parse(JSON.stringify(variables ?? {}));
  for (const path of Array.isArray(accountPaths) ? accountPaths : []) {
    // 内联的按路径赋值：外层闭包在页面里读不到。
    const keys = String(path).split(".");
    let node = payload;
    let reachable = true;
    for (let index = 0; index < keys.length - 1; index += 1) {
      const key = keys[index];
      if (!node[key] || typeof node[key] !== "object" || Array.isArray(node[key])) { reachable = false; break; }
      node = node[key];
    }
    if (!reachable) return { state: "request_unverified", reason: "account_path" };
    node[keys[keys.length - 1]] = account;
  }
  let response = null;
  try {
    response = await fetch(endpoint, {
      method: "POST",
      credentials: "include",
      headers: {
        "Content-Type": "application/json",
        accept: "application/json",
        Authorization: "Bearer " + token,
      },
      body: JSON.stringify({ operationName, query, variables: payload }),
    });
  } catch {
    return { state: "request_failed", reason: "network" };
  }
  const status = typeof response?.status === "number" ? response.status : null;
  let text = "";
  try { text = await response.text(); } catch { return { state: "request_failed", status }; }
  let parsed = null;
  try { parsed = JSON.parse(text); } catch { return { state: "response_unverified", status }; }
  if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
    return { state: "response_unverified", status };
  }
  if (Array.isArray(parsed.errors) && parsed.errors.length > 0) {
    return {
      state: "query_rejected", status,
      errors: parsed.errors.slice(0, 5).map(entry => String(entry?.message ?? "").replace(/\d/g, "0").slice(0, 160)),
    };
  }
  if (!("data" in parsed)) return { state: "response_unverified", status, keys: Object.keys(parsed).sort() };
  return { state: "replied", status, data: parsed.data };
}

function sportsOptional(row, key, kind) {
  if (!(key in row)) return { state: "ok", value: undefined };
  const value = row[key];
  if (value === null || value === undefined) return { state: "ok", value: undefined };
  if (kind === "number") {
    return typeof value === "number" && Number.isFinite(value) ? { state: "ok", value } : { state: "bad", key };
  }
  return typeof value === "string" ? { state: "ok", value } : { state: "bad", key };
}

function sportsResources(data) {
  const rows = data && typeof data === "object" ? data.findResourcesAllByAccount : null;
  if (!Array.isArray(rows)) return { state: "resources_unverified", reason: "resources_not_a_list" };
  const resources = [];
  const seen = new Set();
  for (const row of rows) {
    if (!row || typeof row !== "object" || Array.isArray(row)) {
      return { state: "resources_unverified", reason: "resource_not_an_object" };
    }
    if (!sportsText(row.id) || !sportsText(row.resources_name)) {
      return { state: "resources_unverified", reason: "resource_identity_missing" };
    }
    if (seen.has(row.id)) return { state: "resources_unverified", reason: "resource_id_duplicated" };
    seen.add(row.id);
    const entry = { id: row.id, name: row.resources_name };
    const optional = {
      type: ["resources_type_name", "text"],
      capacity: ["capacity", "text"],
      department: ["admin_dept_name", "text"],
      campus: ["campus_name", "text"],
      building: ["building_name", "text"],
      floor: ["floor_name", "text"],
      available_number: ["available_number", "number"],
      state: ["state", "number"],
      reservable_status: ["reservable_status", "text"],
    };
    for (const [field, [key, kind]] of Object.entries(optional)) {
      const read = sportsOptional(row, key, kind);
      if (read.state !== "ok") return { state: "resources_unverified", reason: "field_type_unverified:" + read.key };
      if (read.value !== undefined) entry[field] = read.value;
    }
    resources.push({ id: row.id, entry });
  }
  return { state: "ok", resources };
}

function sportsSlots(data) {
  const rows = data && typeof data === "object" ? data.findResourcesTimeSlotByResourcesIdAndDate : null;
  if (!Array.isArray(rows)) return { state: "slots_unverified", reason: "slots_not_a_list" };
  const slots = [];
  const seen = new Set();
  for (const row of rows) {
    if (!row || typeof row !== "object" || Array.isArray(row)) {
      return { state: "slots_unverified", reason: "slot_not_an_object" };
    }
    if (!sportsText(row.id)) return { state: "slots_unverified", reason: "slot_identity_missing" };
    if (seen.has(row.id)) return { state: "slots_unverified", reason: "slot_id_duplicated" };
    seen.add(row.id);
    const start = row.kssj;
    const end = row.jssj;
    if (typeof start !== "string" || typeof end !== "string"
      || !sportsClock.test(start) || !sportsClock.test(end) || start >= end) {
      return { state: "slots_unverified", reason: "slot_time_unverified" };
    }
    if (typeof row.canAppointmentNumber !== "number" || !Number.isFinite(row.canAppointmentNumber)) {
      return { state: "slots_unverified", reason: "slot_availability_missing" };
    }
    const entry = { start, end, can_appointment_number: row.canAppointmentNumber };
    if (sportsText(row.canAppointmentNumberDesc)) entry.can_appointment_number_desc = row.canAppointmentNumberDesc;
    if (sportsText(row.canAppointmentNumberDesc_en)) {
      entry.can_appointment_number_desc_en = row.canAppointmentNumberDesc_en;
    }
    slots.push(entry);
  }
  return { state: "ok", slots };
}

// 毫秒时间戳按 UTC+8 换算成 YYYY-MM-DD；只做这一种换算，不猜时区语义。
function sportsDateText(epochMs) {
  const shifted = new Date(epochMs + sportsZoneOffsetMinutes * 60000);
  const year = shifted.getUTCFullYear();
  const month = String(shifted.getUTCMonth() + 1).padStart(2, "0");
  const day = String(shifted.getUTCDate()).padStart(2, "0");
  return year + "-" + month + "-" + day;
}

// 所查日期的 UTC+8 正午：UTC 与 UTC+8 两种取日期口径都落在同一天。
function sportsNoonEpoch(date) {
  const [year, month, day] = String(date).split("-").map(Number);
  return Date.UTC(year, month - 1, day, 12, 0, 0) - sportsZoneOffsetMinutes * 60000;
}

function sportsAppointments(data) {
  const value = data && typeof data === "object" ? data.findAppointmentInformationAllForMobile : null;
  if (!value || typeof value !== "object" || Array.isArray(value)) {
    return { state: "appointments_unverified", reason: "appointments_not_an_object" };
  }
  if (!Array.isArray(value.edges) || typeof value.totalCount !== "number" || !Number.isFinite(value.totalCount)) {
    return { state: "appointments_unverified", reason: "appointments_envelope_unverified" };
  }
  if (!value.pageInfo || typeof value.pageInfo !== "object" || Array.isArray(value.pageInfo)) {
    return { state: "appointments_unverified", reason: "appointments_page_info_unverified" };
  }
  const records = [];
  const seen = new Set();
  for (const edge of value.edges) {
    if (!edge || typeof edge !== "object" || Array.isArray(edge)) {
      return { state: "appointments_unverified", reason: "edge_not_an_object" };
    }
    const node = edge.node;
    if (!node || typeof node !== "object" || Array.isArray(node)) {
      return { state: "appointments_unverified", reason: "node_not_an_object" };
    }
    if (!sportsText(node.id)) return { state: "appointments_unverified", reason: "appointment_identity_missing" };
    if (seen.has(node.id)) return { state: "appointments_unverified", reason: "appointment_id_duplicated" };
    seen.add(node.id);
    if (!sportsText(node.resources_name)) {
      return { state: "appointments_unverified", reason: "appointment_resource_missing" };
    }
    if (typeof node.appointment_date !== "number" || !Number.isFinite(node.appointment_date)) {
      return { state: "appointments_unverified", reason: "appointment_date_unverified" };
    }
    const start = node.start_time;
    const end = node.end_time;
    if (typeof start !== "string" || typeof end !== "string"
      || !sportsClock.test(start) || !sportsClock.test(end) || start >= end) {
      return { state: "appointments_unverified", reason: "appointment_time_unverified" };
    }
    const entry = {
      id: node.id,
      resource: node.resources_name,
      appointment_date: node.appointment_date,
      appointment_date_text: sportsDateText(node.appointment_date),
      start,
      end,
    };
    const optional = {
      resource_type: ["resources_type_name", "text"],
      state: ["state", "number"],
      appointment_state: ["appointment_state", "number"],
      audit_status: ["audit_status", "text"],
      appointment_category: ["appointment_category", "text"],
      need_sign_in: ["need_sign_in", "text"],
      theme: ["theme", "text"],
      person_times: ["person_times", "number"],
      sign_in_time: ["sign_in_time", "number"],
    };
    for (const [field, [key, kind]] of Object.entries(optional)) {
      const read = sportsOptional(node, key, kind);
      if (read.state !== "ok") {
        return { state: "appointments_unverified", reason: "field_type_unverified:" + read.key };
      }
      if (read.value !== undefined) entry[field] = read.value;
    }
    records.push(entry);
  }
  return { state: "ok", records, total_count: value.totalCount };
}

async function querySports(page, args) {
  let reply = await page.evaluate(sportsCall, args);
  if (reply?.state === "route_unverified" && reply.href_path === "/yy-sys/oidc-callback") {
    try {
      await page.waitForFunction(({ origin, routePrefix }) => location.origin === origin
        && location.pathname.startsWith(routePrefix), args, { timeout: 12000 });
    } catch {
      return reply;
    }
    reply = await page.evaluate(sportsCall, args);
  }
  // 第一次进这个站点时，页面已经回到业务路径，但登录回调还没把会话写进 localStorage：
  // 实测新空间的第一次查询报 store_missing，紧接着再跑一次就正常。等它写好再问一次，等不到才照原样报。
  if (reply?.state === "session_unverified" && reply.reason === "store_missing") {
    try {
      await page.waitForFunction(sportsStoreReady, args, { timeout: 12000 });
    } catch {
      return reply;
    }
    reply = await page.evaluate(sportsCall, args);
  }
  return reply;
}

// 会话有没有写进 localStorage。判定与 sportsCall 一致；函数体自包含，只回真假，不带出任何值。
function sportsStoreReady({ storePrefix }) {
  try {
    return Object.keys(localStorage).some(key => {
      if (!key.startsWith(storePrefix)) return false;
      const parsed = JSON.parse(localStorage.getItem(key));
      return Boolean(parsed && typeof parsed.access_token === "string" && parsed.access_token.trim() !== ""
        && parsed.profile && typeof parsed.profile === "object" && typeof parsed.profile.account === "string"
        && parsed.profile.account.trim() !== "");
    });
  } catch {
    return false;
  }
}

async function sportsResourcesCall(page) {
  const reply = await querySports(page, {
    origin: sportsOrigin, routePrefix: sportsRoutePrefix, endpoint: sportsEndpoint,
    storePrefix: sportsStorePrefix, operationName: "findResourcesAllByAccount",
    query: sportsResourcesDoc,
    variables: {
      typeId: "",
      item_name: [],
      filter: { building_code: { eq: "" }, campus_code: { eq: "" }, floor_code: { eq: "" } },
    },
    accountPaths: [],
  });
  if (!reply || reply.state !== "replied") return reply ?? { state: "response_unverified" };
  return sportsResources(reply.data);
}

async function readSports(page, request) {
  if (await open(page, sportsEntry)) return { state: "login_required" };
  if (request.scope === "appointments") {
    const reply = await querySports(page, {
      origin: sportsOrigin, routePrefix: sportsRoutePrefix, endpoint: sportsEndpoint,
      storePrefix: sportsStorePrefix, operationName: "findAppointmentInformationAllForMobile",
      query: sportsAppointmentDoc,
      variables: {
        filter: {
          appointment_state: null,
          appointment_user: { eq: "" },
          audit_status: { in: sportsBookedAuditStatus },
          resources_name: { like: "" },
          state: null,
        },
        first: request.limit,
        offset: request.offset,
        updateAppointmentState: sportsUpdateAppointmentState,
      },
      accountPaths: ["filter.appointment_user.eq"],
    });
    if (!reply || reply.state !== "replied") return reply ?? { state: "response_unverified" };
    const parsed = sportsAppointments(reply.data);
    if (parsed.state !== "ok") return parsed;
    return {
      state: "ok", scope: "my_appointments", service: sportsService,
      limit: request.limit, offset: request.offset,
      total_count: parsed.total_count,
      count: parsed.records.length, empty: parsed.records.length === 0,
      appointments: parsed.records, notes: sportsNotes,
    };
  }
  const resources = await sportsResourcesCall(page);
  if (resources.state !== "ok") return resources;
  if (request.scope === "resources") {
    return {
      state: "ok", scope: "resources", service: sportsService,
      count: resources.resources.length, empty: resources.resources.length === 0,
      resources: resources.resources.map(item => item.entry), notes: sportsNotes,
    };
  }
  const wanted = sportsMatchKey(request.resource);
  const matches = resources.resources.filter(item =>
    sportsMatchKey(item.entry.name) === wanted || sportsMatchKey(item.id) === wanted);
  if (matches.length === 0) {
    return {
      state: "resource_not_found", wanted: request.resource,
      candidate_count: resources.resources.length,
      candidates: resources.resources.slice(0, 10).map(item => ({
        name: sportsMatchKey(item.entry.name), id: item.id,
      })),
    };
  }
  if (matches.length > 1) {
    return {
      state: "resource_ambiguous", wanted: request.resource, matches: matches.length,
      candidates: matches.slice(0, 5).map(item => ({ name: item.entry.name, type: item.entry.type ?? null })),
    };
  }
  const chosen = matches[0];
  const reply = await querySports(page, {
    origin: sportsOrigin, routePrefix: sportsRoutePrefix, endpoint: sportsEndpoint,
    storePrefix: sportsStorePrefix, operationName: "findResourcesTimeSlotByResourcesIdAndDate",
    query: sportsSlotsDoc,
    variables: { resourcesId: chosen.id, date: sportsNoonEpoch(request.date) },
    accountPaths: [],
  });
  if (!reply || reply.state !== "replied") return reply ?? { state: "response_unverified" };
  const parsed = sportsSlots(reply.data);
  if (parsed.state !== "ok") return parsed;
  const report = {
    state: "ok", scope: "resource_slots", service: sportsService,
    resource: chosen.entry.name, resource_query: request.resource, date: request.date,
    count: parsed.slots.length, empty: parsed.slots.length === 0,
    slots: parsed.slots, notes: sportsNotes,
  };
  if (chosen.entry.type !== undefined) report.resource_type = chosen.entry.type;
  return report;
}

async function run() {
  const lookup = await lookupTask(sportsSpace, "sports_space_missing");
  if (!lookup) return;
  const { task, newSpace } = lookup;
  try {
    const pages = await task.pages();
    const page = pages[0] ?? await task.adopt((await task.tabs())[0].page);
    const request = {
      scope: input.scope ?? null,
      resource: input.resource ?? null,
      date: input.date ?? null,
      limit: typeof input.limit === "number" ? input.limit : null,
      offset: typeof input.offset === "number" ? input.offset : null,
    };
    if (request.scope !== "appointments" && request.scope !== "resources" && request.scope !== "slots") {
      emit({ state: "scope_unverified", space: task.spaceId, new_space: newSpace });
      return;
    }
    if (request.scope === "slots" && (!request.resource || !request.date)) {
      emit({ state: "request_unverified", space: task.spaceId, new_space: newSpace });
      return;
    }
    if (request.scope === "appointments" && (request.limit === null || request.offset === null)) {
      emit({ state: "request_unverified", space: task.spaceId, new_space: newSpace });
      return;
    }
    const outcome = await readSports(page, request);
    emit({ ...outcome, space: task.spaceId, new_space: newSpace });
  } catch {
    emit({ state: "browser_error", space: task.spaceId, new_space: newSpace });
  }
}
try { await run(); }
catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }

// 教室查借系统（its.seu.edu.cn/its/crb）只读查询。
// 只发页面自己的两个查询接口：楼宇树与教室占用；不提交任何表单、不点任何按钮、不下载文件。
// 请求都在页面上下文里发（fetch + credentials:"include"），用页面自己的会话，不自己登录、不读任何凭据。
//
// 实测口径（2026-12）：
//   POST /its/crb/back/api/building/booking/tree   请求体 {}            → {code,data,info,success}，data 为校区→楼宇两级树
//   POST /its/crb/back/api/booking/classroom/list  请求体 {campusCode, teachingBuildingCode?, bookingDateList:[日期],
//                                                       classSeatingCapacityNum?} → data 为教室数组，每行带 bookingOrderList 占用
//   两个接口都要求 JSON 请求体与 Content-Type: application/json；bookingDateList 必填（缺省返回 HTTP 400）。
//   同时给出 startTime 与 endTime 时服务端一律返回 success=false / code=500 / info=查询失败，
//   所以本命令不提供时段筛选；bookingDateList 传多个日期时服务端只按一个日期返回占用，故只查一天。

const classroomsOrigin = "https://its.seu.edu.cn";
const classroomsEntry = classroomsOrigin + "/its/crb/front/";
const classroomsBasePath = "/its/crb/back/api";
const classroomsTreePath = "/building/booking/tree";
const classroomsListPath = "/booking/classroom/list";
const classroomsRoutePrefix = "/its/crb/front";
const classroomsSpace = "东南大学教室查借";
const classroomsService = "教室查借";
const classroomsClock = /^([01]\d|2[0-3]):[0-5]\d$/;

const classroomsNotes = [
  "占用记录只保留日期、起止时间与占用类型；占用事由（occupancyReason）、流程号（processId）、借用人与电话一律不输出。",
  "startTime 与 endTime 同时给出时服务端返回「查询失败」，因此不提供时段筛选；bookingDateList 传多个日期时只按一个日期返回占用，故只查一天。",
  "classSeatingCapacityNum 实测只返回上课座位数不小于该值的教室；classSeatingCapacity 等其他筛选参数未实测，未提供。",
  "allowClassBooking / allowSelfStudy / usageStatus 按接口原值输出，其取值含义未实测。",
  "教室列表未实测分页与条数上限：接口不返回分页信息，按一次返回的全部行输出。",
  "bookingOrderList 为 null 时按「该教室当日无占用记录」处理，并在 null_occupancy_rows 里报出这样的行数。",
];

// 发一次页面自己的查询请求。函数体自包含（Ego page.evaluate 不传闭包）。
async function classroomsCall({ origin, routePrefix, basePath, path, body }) {
  if (location.origin !== origin) return { state: "origin_unverified", href_origin: location.origin };
  if (!location.pathname.startsWith(routePrefix)) {
    return { state: "route_unverified", href_path: location.pathname };
  }
  let response = null;
  try {
    response = await fetch(basePath + path, {
      method: "POST",
      credentials: "include",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify(body ?? {}),
    });
  } catch {
    return { state: "request_failed", reason: "network" };
  }
  const status = typeof response?.status === "number" ? response.status : null;
  let text = "";
  try { text = await response.text(); } catch { return { state: "request_failed", status }; }
  let parsed = null;
  try { parsed = JSON.parse(text); } catch {
    // 站点整体不给访问时回的是一张 HTML 提示页（实测校外网络是 HTTP 421「升级维护中」），
    // 这不是接口结构变了：单独报出来，带上状态码和页面标题。
    if (typeof status === "number" && (status < 200 || status >= 300)) {
      const title = (text.match(/<title[^>]*>([^<]{0,200})<\/title>/i)?.[1] ?? "")
        .replace(/[\u0000-\u001f\u007f]/g, " ").replace(/\s+/g, " ").trim().slice(0, 80);
      const blocked = { state: "service_unavailable", status };
      if (title) blocked.title = title;
      return blocked;
    }
    return { state: "response_unverified", status };
  }
  if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
    return { state: "response_unverified", status };
  }
  if (typeof parsed.success !== "boolean") {
    return { state: "response_unverified", status, keys: Object.keys(parsed).sort() };
  }
  if (parsed.success !== true) {
    return {
      state: "query_rejected", status,
      code: typeof parsed.code === "number" ? parsed.code : null,
      info: typeof parsed.info === "string" ? parsed.info.slice(0, 120) : null,
    };
  }
  return { state: "replied", status, data: parsed.data ?? null };
}

function classroomsText(value) {
  return typeof value === "string" && value.trim() !== "";
}

// 楼宇树：校区与楼宇都必须有非空的 label 与 value；children 只能是数组或空。
function classroomsTree(data) {
  if (!Array.isArray(data)) return { state: "tree_unverified", reason: "tree_not_a_list" };
  const campuses = [];
  for (const campus of data) {
    if (!campus || typeof campus !== "object" || Array.isArray(campus)) {
      return { state: "tree_unverified", reason: "campus_not_an_object" };
    }
    if (!classroomsText(campus.label) || !classroomsText(campus.value)) {
      return { state: "tree_unverified", reason: "campus_identity_missing" };
    }
    const children = campus.children;
    if (children !== null && children !== undefined && !Array.isArray(children)) {
      return { state: "tree_unverified", reason: "building_list_unverified" };
    }
    const buildings = [];
    for (const building of Array.isArray(children) ? children : []) {
      if (!building || typeof building !== "object" || Array.isArray(building)) {
        return { state: "tree_unverified", reason: "building_not_an_object" };
      }
      if (!classroomsText(building.label) || !classroomsText(building.value)) {
        return { state: "tree_unverified", reason: "building_identity_missing" };
      }
      buildings.push({ name: building.label, code: building.value });
    }
    campuses.push({ name: campus.label, code: campus.value, buildings });
  }
  return { state: "ok", campuses };
}

// 名称或编码：先精确匹配（优先级不变），无命中再按简称匹配。
// 简称 = 去掉「校区」这类后缀后的名字，按相等、前缀或包含命中；命中多条一律报歧义，绝不猜。
function classroomsNormalize(value) {
  return String(value ?? "").replace(/\s+/g, " ").trim();
}
function classroomsShort(name) {
  return classroomsNormalize(name).replace(/(校区|分校|校园|院区)$/u, "");
}
function classroomsOptions(items) {
  return items.map(item => ({ name: item.name, code: item.code }));
}
function classroomsPick(items, wanted) {
  const exact = items.filter(item => item.name === wanted || item.code === wanted);
  if (exact.length === 1) return { state: "ok", item: exact[0], match: "exact" };
  if (exact.length > 1) return { state: "ambiguous", matches: exact.length, candidates: classroomsOptions(exact) };
  const target = classroomsShort(wanted);
  if (target === "") return { state: "not_found", matches: 0, available: classroomsOptions(items) };
  const loose = items.filter(item => {
    const name = classroomsShort(item.name);
    return name === target || classroomsNormalize(item.code) === target ||
      name.startsWith(target) || name.includes(target);
  });
  if (loose.length === 1) return { state: "ok", item: loose[0], match: "short" };
  if (loose.length === 0) return { state: "not_found", matches: 0, available: classroomsOptions(items) };
  return { state: "ambiguous", matches: loose.length, candidates: classroomsOptions(loose) };
}

// 可选字段：缺失或 null 就省略；出现了但类型不对就算结构变化。
function classroomsOptional(row, key, kind) {
  if (!(key in row)) return { state: "ok", value: undefined };
  const value = row[key];
  if (value === null || value === undefined) return { state: "ok", value: undefined };
  if (kind === "number") {
    return typeof value === "number" && Number.isFinite(value) ? { state: "ok", value } : { state: "bad", key };
  }
  return typeof value === "string" ? { state: "ok", value } : { state: "bad", key };
}

// 教室行与占用记录：任何一格核验不过就整条作废。
// bookingOrderList 为 null 是服务端自己表明「无占用记录」，按空列表处理并计数。
function classroomsRows(data, date) {
  if (!Array.isArray(data)) return { state: "rows_unverified", reason: "rows_not_a_list" };
  const rows = [];
  const seen = new Set();
  let nullOccupancy = 0;
  for (const row of data) {
    if (!row || typeof row !== "object" || Array.isArray(row)) {
      return { state: "rows_unverified", reason: "row_not_an_object" };
    }
    if (!classroomsText(row.classroomCode) || !classroomsText(row.classroomName)) {
      return { state: "rows_unverified", reason: "classroom_identity_missing" };
    }
    if (seen.has(row.classroomCode)) return { state: "rows_unverified", reason: "classroom_code_duplicated" };
    seen.add(row.classroomCode);
    if (row.bookingOrderList === null) nullOccupancy += 1;
    else if (!Array.isArray(row.bookingOrderList)) {
      return { state: "rows_unverified", reason: "occupancy_not_a_list" };
    }
    const occupancy = [];
    for (const order of Array.isArray(row.bookingOrderList) ? row.bookingOrderList : []) {
      if (!order || typeof order !== "object" || Array.isArray(order)) {
        return { state: "occupancy_unverified", reason: "order_not_an_object" };
      }
      if (order.occupancyDate !== date) {
        return { state: "occupancy_unverified", reason: "occupancy_date_mismatch" };
      }
      const start = order.startTime;
      const end = order.endTime;
      if (typeof start !== "string" || typeof end !== "string"
        || !classroomsClock.test(start) || !classroomsClock.test(end) || start >= end) {
        return { state: "occupancy_unverified", reason: "occupancy_time_unverified" };
      }
      if (!classroomsText(order.occupancyTypeName)) {
        return { state: "occupancy_unverified", reason: "occupancy_type_missing" };
      }
      const entry = { start, end, type: order.occupancyTypeName };
      if (classroomsText(order.occupancyType)) entry.type_code = order.occupancyType;
      occupancy.push(entry);
    }
    const entry = {
      classroom_code: row.classroomCode,
      classroom_name: row.classroomName,
      occupied: occupancy.length > 0,
      occupancy,
    };
    const optional = {
      campus_name: ["campusName", "text"],
      building_name: ["teachingBuildingName", "text"],
      floor: ["floor", "text"],
      seats: ["classSeatingCapacity", "text"],
      exam_seats: ["examSeatingCapacity", "text"],
      classroom_type: ["classroomTypeCodeName", "text"],
      allow_class_booking: ["allowClassBooking", "text"],
      allow_self_study: ["allowSelfStudy", "text"],
      outlets: ["outletCount", "number"],
    };
    for (const [field, [key, kind]] of Object.entries(optional)) {
      const read = classroomsOptional(row, key, kind);
      if (read.state !== "ok") return { state: "rows_unverified", reason: "field_type_unverified:" + read.key };
      if (read.value !== undefined) entry[field] = read.value;
    }
    const config = row.usageConfig;
    if (config !== null && config !== undefined) {
      if (typeof config !== "object" || Array.isArray(config)) {
        return { state: "rows_unverified", reason: "usage_config_unverified" };
      }
      if ("usageStatus" in config && config.usageStatus !== null && typeof config.usageStatus !== "string") {
        return { state: "rows_unverified", reason: "usage_status_unverified" };
      }
      if (typeof config.usageStatus === "string") entry.usage_status = config.usageStatus;
    }
    rows.push(entry);
  }
  return { state: "ok", rows, nullOccupancy };
}

async function readClassrooms(page, request) {
  if (await open(page, classroomsEntry)) return { state: "login_required" };
  const tree = await page.evaluate(classroomsCall, {
    origin: classroomsOrigin, routePrefix: classroomsRoutePrefix,
    basePath: classroomsBasePath, path: classroomsTreePath, body: {},
  });
  if (!tree || tree.state !== "replied") return tree ?? { state: "response_unverified" };
  const parsed = classroomsTree(tree.data);
  if (parsed.state !== "ok") return parsed;
  if (!request.campus) {
    return {
      state: "ok", scope: "campus_tree", service: classroomsService,
      count: parsed.campuses.length, empty: parsed.campuses.length === 0,
      campuses: parsed.campuses, notes: classroomsNotes,
    };
  }
  const campus = classroomsPick(parsed.campuses, request.campus);
  if (campus.state === "not_found") {
    return { state: "campus_not_found", wanted: request.campus, available: campus.available };
  }
  if (campus.state === "ambiguous") {
    return {
      state: "campus_ambiguous", wanted: request.campus, matches: campus.matches, candidates: campus.candidates,
    };
  }
  let building = null;
  let buildingMatch = null;
  if (request.building) {
    const picked = classroomsPick(campus.item.buildings, request.building);
    if (picked.state === "not_found") {
      return {
        state: "building_not_found", wanted: request.building, campus: campus.item.name,
        available: picked.available,
      };
    }
    if (picked.state === "ambiguous") {
      return {
        state: "building_ambiguous", wanted: request.building, campus: campus.item.name,
        matches: picked.matches, candidates: picked.candidates,
      };
    }
    building = picked.item;
    buildingMatch = picked.match;
  }
  const body = { campusCode: campus.item.code, bookingDateList: [request.date] };
  if (building) body.teachingBuildingCode = building.code;
  if (typeof request.seats === "number") body.classSeatingCapacityNum = request.seats;
  const list = await page.evaluate(classroomsCall, {
    origin: classroomsOrigin, routePrefix: classroomsRoutePrefix,
    basePath: classroomsBasePath, path: classroomsListPath, body,
  });
  if (!list || list.state !== "replied") return list ?? { state: "response_unverified" };
  const rows = classroomsRows(list.data, request.date);
  if (rows.state !== "ok") return rows;
  const report = {
    state: "ok", scope: "classroom_occupancy", service: classroomsService,
    campus: campus.item.name, campus_code: campus.item.code,
    campus_query: request.campus, campus_match: campus.match,
    date: request.date,
    count: rows.rows.length, empty: rows.rows.length === 0,
    null_occupancy_rows: rows.nullOccupancy,
    classrooms: rows.rows, notes: classroomsNotes,
  };
  if (building) {
    report.building = building.name; report.building_code = building.code;
    report.building_query = request.building; report.building_match = buildingMatch;
  }
  if (typeof request.seats === "number") report.seats = request.seats;
  return report;
}

async function run() {
  const lookup = await lookupTask(classroomsSpace, "classrooms_space_missing");
  if (!lookup) return;
  const { task, newSpace } = lookup;
  try {
    const pages = await task.pages();
    const page = pages[0] ?? await task.adopt((await task.tabs())[0].page);
    const request = {
      campus: input.campus ?? null,
      building: input.building ?? null,
      date: input.date ?? null,
      seats: typeof input.seats === "number" ? input.seats : null,
    };
    if (!request.date) {
      emit({ state: "date_unverified", space: task.spaceId, new_space: newSpace });
      return;
    }
    const outcome = await readClassrooms(page, request);
    emit({ ...outcome, space: task.spaceId, new_space: newSpace });
  } catch {
    emit({ state: "browser_error", space: task.spaceId, new_space: newSpace });
  }
}
try { await run(); }
catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }

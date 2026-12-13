
// 只读图书馆导航：只按标签点「我的图书馆」「当前借阅」「空间预约」和校区标题，
// 不续借、不预约、不发任何页面之外的请求。

const libraryExactText = label => "text=" + JSON.stringify(label);
const librarySleep = () => new Promise(resolve => setTimeout(resolve, 250));

const loansSpace = "东南大学图书馆借阅";
const loansOrigin = "https://libopac.seu.edu.cn";
const loansAuthOrigin = "https://auth.seu.edu.cn";
const loansStartPath = "/opac/search_adv.php";
const loansReaderPath = "/reader/redr_info.php";
const loansListPath = "/reader/book_lst.php";
const loansEntryLabel = "我的图书馆";
const loansCurrentLabel = "当前借阅";
const loansEmptyText = "您的该项记录为空！";
const loansTitleHeaders = ["题名", "书名"];
const loansBorrowHeaders = ["借阅日期"];
const loansDueHeaders = ["应还日期", "应还时间"];

const roomsSpace = "东南大学图书馆研修间";
const roomsOrigin = "https://libic.seu.edu.cn";
const roomsAuthOrigin = "https://auth.seu.edu.cn";
const roomsMenuLabel = "空间预约";

function libraryRoute() {
  return { origin: location.origin, path: location.pathname };
}

// 只数最内层的可见元素，避免祖先与子节点重复计数。
function libraryLeafTargets(label) {
  return [...document.querySelectorAll("*")]
    .filter(node => node.children.length === 0
      && node.textContent.trim() === label
      && node.getClientRects().length)
    .length;
}

// 当前借阅页只读视图；函数体自包含（Ego page.evaluate 不传闭包）。
function loansView({ origin, listPath, emptyText, titleHeaders, borrowHeaders, dueHeaders }) {
  if (location.origin !== origin || location.pathname !== listPath) {
    return { state: "route_unverified" };
  }
  const box = document.querySelector("#mainbox");
  if (!box || !box.getClientRects().length) return null;
  const collapse = text => text.replace(/\s+/g, " ").trim();
  const tables = [...box.querySelectorAll("table")].filter(table => table.getClientRects().length);
  const emptyMarkers = [...box.querySelectorAll("strong.iconerr")].filter(marker =>
    marker.getClientRects().length && collapse(marker.textContent) === emptyText);
  if (emptyMarkers.length === 1 && !tables.length) {
    return { state: "empty", empty_text: emptyText, headers: [], records: [] };
  }
  if (emptyMarkers.length) return { state: "table_unverified" };
  const read = table => {
    const rows = [...table.querySelectorAll("tr")]
      .map(row => [...row.querySelectorAll("th, td")].map(cell => collapse(cell.textContent)));
    const headerIndex = rows.findIndex(cells => cells.length
      && titleHeaders.some(name => cells.includes(name))
      && borrowHeaders.some(name => cells.includes(name))
      && dueHeaders.some(name => cells.includes(name)));
    if (headerIndex < 0) return null;
    const headers = rows[headerIndex];
    // 同一列名出现多次（题名与书名并存）就无法确定读哪一列。
    const pick = names => {
      const found = headers.flatMap((text, index) => names.includes(text) ? [index] : []);
      return found.length === 1 ? found[0] : -1;
    };
    const title = pick(titleHeaders);
    const borrow = pick(borrowHeaders);
    const due = pick(dueHeaders);
    if (title < 0 || borrow < 0 || due < 0) return null;
    const records = rows.slice(headerIndex + 1).flatMap(cells => cells.length ? [{
      title: cells[title] ?? "",
      borrow_date: cells[borrow] ?? "",
      due_date: cells[due] ?? "",
    }] : []);
    return { headers, records };
  };
  const found = tables.map(read).filter(Boolean);
  if (found.length !== 1 || !found[0].records.length) {
    return { state: "table_unverified", tables: tables.length, matched: found.length };
  }
  if (found[0].records.some(record => !record.title || !record.borrow_date || !record.due_date)) {
    return { state: "rows_unverified", headers: found[0].headers };
  }
  return { state: "ok", headers: found[0].headers, records: found[0].records };
}

// 连续两次读到相同结果才认为列表稳定。
async function settleLoans(page, options, timeout = 12000) {
  const deadline = Date.now() + timeout;
  let previous = null;
  let last = null;
  while (Date.now() < deadline) {
    const view = await page.evaluate(loansView, options).catch(() => null);
    if (view) last = view;
    if (view?.state === "ok" || view?.state === "empty") {
      const signature = JSON.stringify([view.state, view.headers, view.records]);
      if (signature === previous) return view;
      previous = signature;
    } else {
      previous = null;
    }
    await librarySleep();
  }
  return last ?? { state: "stale_unverified" };
}

// 等标签唯一可见后点击，再核验落到指定路径。
async function libraryClickLabel(page, label, expectedPath, clickLabel, timeout = 12000) {
  const waitDeadline = Date.now() + timeout;
  let count = 0;
  while (Date.now() < waitDeadline) {
    count = await page.evaluate(libraryLeafTargets, label).catch(() => 0);
    if (count) break;
    await librarySleep();
  }
  // 一个都没等到是「入口没出现」（页面没加载出来、站点不给访问），和「有好几个」不是一回事。
  if (count === 0) return { state: "loans_entry_missing", label, count };
  if (count !== 1) return { state: "loans_entry_ambiguous", label, count };
  await page.click(libraryExactText(label), { label: clickLabel });
  const routeDeadline = Date.now() + timeout;
  while (Date.now() < routeDeadline) {
    const current = await page.evaluate(libraryRoute).catch(() => null);
    if (current?.origin === loansOrigin && current.path === expectedPath) return null;
    if (await atLogin(page)) return { state: "login_required" };
    await librarySleep();
  }
  const current = await page.evaluate(libraryRoute).catch(() => null);
  return { state: "route_unverified", path: current?.path };
}

async function readLoans(page, timeout = 12000) {
  // 每次都从检索页开始走完整条只读路径，不复用停在别处的文档。
  let current = await page.evaluate(libraryRoute).catch(() => null);
  if (!current || current.origin !== loansOrigin || current.path !== loansStartPath) {
    if (await open(page, input.url)) return { state: "login_required" };
    current = await page.evaluate(libraryRoute).catch(() => null);
  } else if (await atLogin(page)) {
    return { state: "login_required" };
  }
  if (!current || current.origin !== loansOrigin) {
    return { state: "origin_unverified", path: current?.path };
  }
  if (current.path !== loansStartPath) return { state: "route_unverified", path: current.path };
  const entry = await libraryClickLabel(page, loansEntryLabel, loansReaderPath, "进入我的图书馆", timeout);
  if (entry) return entry;
  const list = await libraryClickLabel(page, loansCurrentLabel, loansListPath, "打开当前借阅", timeout);
  if (list) return list;
  return await settleLoans(page, {
    origin: loansOrigin, listPath: loansListPath, emptyText: loansEmptyText,
    titleHeaders: loansTitleHeaders, borrowHeaders: loansBorrowHeaders, dueHeaders: loansDueHeaders,
  }, timeout);
}

// 研修间：只读菜单结构；函数体自包含。
function roomsProbe({ origin, menuLabel, campus }) {
  if (location.origin !== origin) return { state: "origin_unverified" };
  const itemsOf = title => {
    const scope = title.closest("li.el-submenu") ?? title.parentElement;
    if (!scope) return [];
    return [...scope.querySelectorAll("li.el-menu-item")]
      .filter(node => node.getClientRects().length)
      .map(node => node.textContent.trim());
  };
  const menus = [...document.querySelectorAll("li.menu-title > .el-submenu__title")];
  const menuMatches = menus.flatMap((node, index) =>
    node.textContent.trim() === menuLabel && node.getClientRects().length ? [index] : []);
  const menu = menuMatches.length === 1 ? menus[menuMatches[0]].closest("li.menu-title") : null;
  const titles = [...document.querySelectorAll(".el-submenu__title")];
  const campusMatches = titles.flatMap((node, index) =>
    menu?.contains(node) && node.textContent.trim() === campus && node.getClientRects().length
      ? [{ index, expanded: !!node.closest("li.el-submenu")?.classList.contains("is-opened"), items: itemsOf(node) }]
      : []);
  return { menuMatches, menuOpen: !!menu?.classList.contains("is-opened"), campusMatches };
}

async function readRooms(page, campus, timeout = 12000) {
  let current = await page.evaluate(libraryRoute).catch(() => null);
  if (!current || current.origin !== roomsOrigin) {
    if (await open(page, input.url)) return { state: "login_required" };
    current = await page.evaluate(libraryRoute).catch(() => null);
  } else if (await atLogin(page)) {
    return { state: "login_required" };
  }
  if (current?.origin !== roomsOrigin) current = await page.evaluate(libraryRoute).catch(() => null);
  if (!current || current.origin !== roomsOrigin) {
    return { state: "origin_unverified", path: current?.path };
  }
  const options = { origin: roomsOrigin, menuLabel: roomsMenuLabel, campus };
  const deadline = Date.now() + timeout;
  let clickedMenu = false;
  let clickedCampus = false;
  let previous = null;
  while (Date.now() < deadline) {
    const probe = await page.evaluate(roomsProbe, options).catch(() => null);
    if (probe?.state) return probe;
    if (!probe) {
      await librarySleep();
      continue;
    }
    if (probe.menuMatches.length > 1) {
      return { state: "rooms_menu_ambiguous", count: probe.menuMatches.length };
    }
    if (probe.menuMatches.length === 1 && !probe.menuOpen && !clickedMenu) {
      await page.click("css=li.menu-title > .el-submenu__title >> nth=" + probe.menuMatches[0],
        { label: "展开空间预约" });
      clickedMenu = true;
      previous = null;
      await librarySleep();
      continue;
    }
    if (probe.campusMatches.length > 1) {
      return { state: "rooms_campus_ambiguous", count: probe.campusMatches.length };
    }
    if (probe.campusMatches.length === 1) {
      const target = probe.campusMatches[0];
      if (!target.items.length) {
        if (!target.expanded && !clickedCampus) {
          await page.click("css=.el-submenu__title >> nth=" + target.index, { label: "展开校区空间" });
          clickedCampus = true;
          previous = null;
          await librarySleep();
          continue;
        }
      } else {
        const signature = JSON.stringify(target.items);
        if (signature === previous) return { state: "ok", campus, items: target.items };
        previous = signature;
      }
    }
    await librarySleep();
  }
  return { state: "stale_unverified" };
}

// 区域与日期都给出时，读取房间和页面标示的时间范围。
const roomsReservePath = "/ic-web/reserve";
const roomsDateSelector = "css=.el-date-editor input";

function roomsAreaProbe({ origin, menuLabel, campus, area }) {
  if (location.origin !== origin) return { state: "origin_unverified" };
  const menu = [...document.querySelectorAll("li.menu-title > .el-submenu__title")]
    .find(node => node.getClientRects().length && node.textContent.trim() === menuLabel)?.parentElement;
  const group = [...menu?.querySelectorAll(".el-submenu__title") ?? []]
    .find(node => node.getClientRects().length && node.textContent.trim() === campus)?.closest("li.el-submenu");
  const items = [...document.querySelectorAll("li.el-menu-item")];
  const matches = items.flatMap((node, index) => {
    if (!group?.contains(node) || !node.getClientRects().length) return [];
    const text = node.textContent.trim();
    return text === area || text.startsWith(area)
      ? [{ index, text, active: node.classList.contains("is-active") }]
      : [];
  });
  return { matches };
}

// 采集同文档时间门槛（自包含）：documentStarted + performance.now()。
function roomsGate() {
  return { documentStarted: performance.timeOrigin, startedAt: performance.now() };
}

function roomsDateValue() {
  const input = document.querySelector(".el-date-editor input");
  return input && input.getClientRects().length ? input.value : null;
}

// 占用视图；函数体自包含（Ego page.evaluate 不传闭包）。
function roomsOccupancyView({ origin, date, reservePath, resvDates, baseline }) {
  if (location.origin !== origin) return { state: "origin_unverified", path: location.pathname };
  const input = document.querySelector(".el-date-editor input");
  if (!input || !input.getClientRects().length) return null;
  if (input.value !== date) return { state: "date_unverified", value: input.value };
  const startedAt = baseline?.documentStarted === performance.timeOrigin ? baseline.startedAt : 0;
  // 必须是页面自己发出的那条同源 2xx；只比 origin、pathname 与我们请求的日期，
  // 这条请求的其它 query 一律不读、不回传。
  const replied = performance.getEntriesByType("resource").some(request => {
    if (request.startTime < startedAt || request.responseEnd <= 0) return false;
    if (!["xmlhttprequest", "fetch"].includes(request.initiatorType)) return false;
    if (!(request.responseStatus >= 200 && request.responseStatus < 300)) return false;
    let url;
    try { url = new URL(request.name); } catch { return false; }
    return url.origin === origin && url.pathname === reservePath
      && url.searchParams.get("resvDates") === resvDates;
  });
  if (!replied) return null;
  const blocks = [...document.querySelectorAll(".time-wrapp")].filter(node => node.getClientRects().length);
  if (!blocks.length) return null;
  const parseClock = text => {
    const match = /^(\d{1,2}):(\d{2})$/.exec(text.trim());
    if (!match) return null;
    const hour = Number(match[1]);
    const minute = Number(match[2]);
    return hour < 24 && minute < 60 ? hour * 60 + minute : null;
  };
  const format = minutes =>
    String(Math.floor(minutes / 60)).padStart(2, "0") + ":" + String(minutes % 60).padStart(2, "0");
  const readRow = row => {
    const knownLayers = ["timeLine", "line", "tip", "error", "allDay", "nowItem"];
    if ([...row.children].some(node => node.getClientRects().length &&
      !knownLayers.some(name => node.classList.contains(name)))) return null;
    const ticks = [...row.querySelectorAll(".timeLine > .timeItem")]
      .filter(node => node.getClientRects().length);
    const anchors = ticks.map(node => ({
      minutes: parseClock(node.textContent),
      left: node.getBoundingClientRect().left,
    }));
    if (anchors.length < 2 || anchors.some(anchor => anchor.minutes === null)) return null;
    const ratios = [];
    for (let index = 1; index < anchors.length; index++) {
      const span = anchors[index].left - anchors[index - 1].left;
      const hours = (anchors[index].minutes - anchors[index - 1].minutes) / 60;
      if (!(span > 0) || !(hours > 0)) return null;
      ratios.push(span / hours);
    }
    const first = anchors[0];
    const last = anchors[anchors.length - 1];
    const ratio = (last.left - first.left) / ((last.minutes - first.minutes) / 60);
    if (!(ratio > 0) || ratios.some(value => Math.abs(value - ratio) > ratio * 0.02)) return null;
    const windowStart = first.minutes;
    // 时间区间最后边界是最后一个小时刻度的结束时间。
    const windowEnd = last.minutes + 60;
    const at = px => Math.round(windowStart + ((px - first.left) / ratio) * 60);
    const segments = [];
    // 遮罩种类写在这里而不是顶层常量：page.evaluate 不传闭包。
    const overlayKinds = [[".error", "reserved"], [".allDay", "unavailable"], [".nowItem", "unavailable"]];
    for (const [selector, kind] of overlayKinds) {
      for (const node of row.querySelectorAll(selector)) {
        if (!node.getClientRects().length) continue;
        // 只取几何，不读遮罩里的任何文字（可能是预约人）。
        const box = node.getBoundingClientRect();
        let start = at(box.left);
        let end = at(box.left + box.width);
        // Eliminate the border and subpixel offset between the timeline and overlay.
        if (start < windowStart && start + 2 >= windowStart) start = windowStart;
        if (end > windowEnd && end - 2 <= windowEnd) end = windowEnd;
        if (box.width > 0 && start >= windowStart && end <= windowEnd && start < end) {
          segments.push({ kind, start: format(start), end: format(end) });
        } else {
          // 几何拿不准就不下结论：既不说已预约，也不说全天不可预约。
          segments.push({
            kind: "unverified", start: format(windowStart), end: format(windowEnd),
            reason: kind === "reserved" ? "reserved_bounds_unverified" : "mask_bounds_unverified",
          });
        }
      }
    }
    return { window: { start: format(windowStart), end: format(windowEnd) }, segments };
  };
  const rooms = blocks.map(block => {
    const title = block.querySelector(".title");
    const name = title ? (title.querySelector("p")?.textContent.trim() ?? "") : "";
    const rows = [...block.querySelectorAll(".time")].filter(node => node.getClientRects().length);
    const read = rows.map(readRow);
    if (!rows.length || read.some(row => row === null)) {
      return { name, state: "unverified", reason: "timeline_unverified", segments: [] };
    }
    const span = read[0].window;
    if (read.some(row => row.window.start !== span.start || row.window.end !== span.end)) {
      return { name, state: "unverified", reason: "timeline_unverified", segments: [] };
    }
    return { name, state: "ok", window: span, segments: read.flatMap(row => row.segments) };
  });
  const first = rooms.find(room => room.state === "ok");
  if (!first || rooms.some(room =>
    room.state === "ok" && (room.window.start !== first.window.start || room.window.end !== first.window.end))) {
    return { state: "window_unverified" };
  }
  return {
    state: "ok", date,
    window: first.window,
    rooms,
  };
}

// 连续两次读到相同结果才认为占用稳定。
async function settleRoomsOccupancy(page, options, timeout = 12000) {
  const deadline = Date.now() + timeout;
  let previous = null;
  while (Date.now() < deadline) {
    const view = await page.evaluate(roomsOccupancyView, options).catch(() => null);
    if (view && view.state !== "ok") return view;
    if (view) {
      const signature = JSON.stringify([view.window, view.rooms]);
      if (signature === previous) return view;
      previous = signature;
    } else {
      previous = null;
    }
    await librarySleep();
  }
  return { state: "stale_unverified" };
}

async function readRoomsOccupancy(page, campus, area, date, timeout = 12000) {
  if (await page.evaluate(roomsDateValue).catch(() => null)) {
    // Selecting the same area and date leaves the previous response in place.
    await page.reload();
  }
  const menu = await readRooms(page, campus, timeout);
  if (menu.state !== "ok") return menu;
  // 点击区域前先记时间门槛：之后只认这次点击之后页面自己发出的请求。
  const areaGate = await page.evaluate(roomsGate).catch(() => null);
  if (!areaGate) return { state: "stale_unverified" };
  const areaOptions = { origin: roomsOrigin, menuLabel: roomsMenuLabel, campus, area };
  const probe = await page.evaluate(roomsAreaProbe, areaOptions).catch(() => null);
  if (probe?.state) return probe;
  if (!probe || probe.matches.length !== 1) {
    return {
      state: probe?.matches.length ? "rooms_area_ambiguous" : "rooms_area_not_found",
      count: probe?.matches.length ?? 0,
    };
  }
  const chosen = probe.matches[0];
  // 只点区域菜单项；任何时段都不点。
  await page.click("css=li.el-menu-item >> nth=" + chosen.index, { label: "选择空间区域" });
  // 点完再核一次：当前激活区域必须仍是我们点的那一项。
  const active = await page.evaluate(roomsAreaProbe, areaOptions).catch(() => null);
  if (active?.state) return active;
  if (!active || active.matches.length !== 1 || active.matches[0].text !== chosen.text || !active.matches[0].active) {
    return { state: "rooms_area_unverified" };
  }
  const readyDeadline = Date.now() + timeout;
  let current = null;
  while (Date.now() < readyDeadline) {
    current = await page.evaluate(roomsDateValue).catch(() => null);
    if (current !== null) break;
    await librarySleep();
  }
  if (current === null) return { state: "date_editor_unavailable" };
  let baseline = areaGate;
  if (current !== date) {
    // 入场日期已经是请求值时再填一遍不会触发请求：复用点击区域那次的真实请求。
    // 日期不同则以填日期前的门槛为准，防止站点串返回旧区域的数据。
    baseline = await page.evaluate(roomsGate).catch(() => null);
    if (!baseline) return { state: "stale_unverified" };
    await page.fill(roomsDateSelector, date);
    await page.press(roomsDateSelector, "Enter");
  }
  const view = await settleRoomsOccupancy(page, {
    origin: roomsOrigin, date, reservePath: roomsReservePath,
    resvDates: date.replace(/-/g, ""), baseline,
  }, timeout);
  if (view.state !== "ok") return view;
  return { ...view, campus, area: chosen.text, date };
}

async function libraryRun({ name, missingState, origins, url, tabState, read }) {
  const lookup = await lookupTask(name, missingState);
  if (!lookup) return;
  const { task, newSpace } = lookup;
  try {
    const tabs = await task.tabs();
    const serviceTabs = tabs.filter(tab => {
      try {
        return origins.includes(new URL(tab.url).origin);
      } catch {
        return false;
      }
    });
    const blank = tabs.length === 1 && tabs[0].url === "about:blank";
    // 新建空间的唯一初始标签是 chrome:，只在页面数也恰为 1 时接受。
    const fresh = newSpace && tabs.length === 1 && (await task.pages()).length === 1;
    // 只接手图书馆自己的标签，绝不碰用户空间里的其它页面。
    let target = serviceTabs.length === 1 ? serviceTabs[0] : null;
    if (!target && !serviceTabs.length && (blank || fresh)) target = tabs[0];
    if (!target) {
      emit({ state: tabState, space: task.spaceId });
      return;
    }
    const page = target.label ? task.page(target.label) : await task.adopt(target.page);
    if (!serviceTabs.length) await open(page, url);
    const outcome = await read(page);
    if (outcome.state === "login_required") await task.handOff();
    emit({ ...outcome, new_space: newSpace, space: task.spaceId });
  } catch {
    emit({ state: "browser_error", space: task.spaceId });
  }
}

async function run() {
  if (input.kind === "rooms") {
    await libraryRun({
      name: roomsSpace, missingState: "rooms_space_missing",
      origins: [roomsOrigin, roomsAuthOrigin], url: input.url,
      tabState: "rooms_tab_ambiguous",
      read: page => input.area && input.date
        ? readRoomsOccupancy(page, input.campus, input.area, input.date)
        : readRooms(page, input.campus),
    });
    return;
  }
  await libraryRun({
    name: loansSpace, missingState: "loans_space_missing",
    origins: [loansOrigin, loansAuthOrigin], url: input.url,
    tabState: "loans_tab_ambiguous",
    read: page => readLoans(page),
  });
}
try { await run(); }
catch { emit({ state: "browser_error", space: input.space }); }

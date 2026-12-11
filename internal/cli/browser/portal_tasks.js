
const tasksSpace = "东南大学个人中心待办";
const tasksOrigin = "https://todo.seu.edu.cn";
const tasksPath = "/h5/pages/my/TodoList";
const tasksUrl = tasksOrigin + tasksPath;
// 进入页面后默认选中「我的申请」。
const tasksViews = { pending: "我的待办", applications: "我的申请" };
// 列表请求路径来自真实页面；首屏固定 pageNum=1。
const tasksEndpoints = {
  "我的待办": "/api/v1/flow/flowTaskInfo/flowTaskInfos/my/todo/page",
  "我的申请": "/api/v1/flow/flowTaskInfo/flowTaskInfos/my/apply/page",
};
const tasksEmptyText = "暂无数据";

function tasksRoute() {
  return { origin: location.origin, path: location.pathname };
}

// 桌面和移动版分别使用各自的标签容器与选中标记。
function tasksTabs(wanted) {
  const desktop = [...document.querySelectorAll(".pc-tab-item")];
  const mobile = [...document.querySelectorAll(".common-tab .tab")];
  if (desktop.length && mobile.length) return { matches: [], selected: [] };
  const selector = desktop.length ? ".pc-tab-item" : ".common-tab .tab";
  const tabs = desktop.length ? desktop : mobile;
  const active = desktop.length ? "pc-tab-act" : "tab-active";
  return {
    selector,
    active,
    matches: tabs.flatMap((tab, index) => tab.textContent.trim() === wanted ? [index] : []),
    selected: tabs.filter(tab => tab.classList.contains(active))
      .map(tab => tab.textContent.trim()),
  };
}

// 采集同文档时间门槛（自包含）：documentStarted + performance.now()。
function tasksGate() {
  return { documentStarted: performance.timeOrigin, startedAt: performance.now() };
}

// 只认：同源 + 该路由 + 所选标签 + 这次页面自己发出的同源成功列表请求。
// 每张卡片只读项目名、服务来源和显示时间；.card-btn 是「查看」操作入口而不是状态，
// 不读它；也不读申请人、正文、链接或编号。未实际验证的字段一律省略。
// 函数体自包含（Ego page.evaluate 不传闭包）。
function tasksView({ origin, path, wanted, baseline, listPath, params, emptyText, selector = ".pc-tab-item", active = "pc-tab-act" }) {
  if (location.origin !== origin) return { state: "origin_unverified" };
  if (location.pathname !== path) return { state: "route_unverified" };
  const startedAt = baseline?.documentStarted === performance.timeOrigin ? baseline.startedAt : 0;
  const entries = performance.getEntriesByType("resource").filter(request => {
    if (request.startTime < startedAt || request.responseEnd <= 0) return false;
    if (!["xmlhttprequest", "fetch"].includes(request.initiatorType)) return false;
    if (!(request.responseStatus >= 200 && request.responseStatus < 300)) return false;
    let url;
    try { url = new URL(request.name); } catch { return false; }
    if (url.origin !== origin || url.pathname !== listPath) return false;
    return Object.entries(params).every(([key, value]) => url.searchParams.get(key) === value);
  });
  if (!entries.length) return null;
  const completed = entries.at(-1);
  const load = [performance.timeOrigin, entries.length, completed.startTime, completed.responseEnd];
  const tabs = [...document.querySelectorAll(selector)];
  const selected = tabs.filter(tab => tab.classList.contains(active));
  if (selected.length !== 1 || selected[0].textContent.trim() !== wanted) return null;
  if ([...document.querySelectorAll('[class*="loading"]')].some(node => node.getClientRects().length)) return null;
  const emptyNode = document.querySelector(".common-empty");
  const emptyTextSeen = emptyNode && emptyNode.getClientRects().length
    ? emptyNode.textContent.trim() : null;
  const readCard = card => {
    const text = selector => card.querySelector(selector)?.textContent.trim().replace(/\s+/g, " ") ?? "";
    const name = text(".name");
    const source = text(".source");
    if (!name || !source) return null;
    // 只取显示时间；页面上没有就留空，不推算。
    const applyAt = text(".applyAt");
    return { name, source, apply_at: applyAt || null };
  };
  // 只读首批可见卡片；不点卡片、不点按钮。
  const cards = [...document.querySelectorAll(".list-wrapper > .card")]
    .filter(card => card.getClientRects().length);
  const records = cards.map(readCard);
  if (records.some(record => record === null)) return null;
  // 既没有卡片也没有精确的空标记，说明还在加载或结构不可核验。
  if (!records.length && emptyTextSeen !== emptyText) return null;
  if (records.length && emptyTextSeen) return { state: "list_ambiguous" };
  return { state: "ok", load, empty: !records.length, records };
}

// 连续两次读到相同结果才认为列表稳定。
async function settleTasks(page, options, timeout = 12000) {
  const deadline = Date.now() + timeout;
  let previous = null;
  while (Date.now() < deadline) {
    const view = await page.evaluate(tasksView, options).catch(() => null);
    if (view && view.state !== "ok") return view;
    if (view) {
      const signature = JSON.stringify([view.empty, view.records, view.load]);
      if (signature === previous) return view;
      previous = signature;
    } else {
      previous = null;
    }
    await new Promise(resolve => setTimeout(resolve, 250));
  }
  return { state: "stale_unverified" };
}

// 标签栏由页面脚本渲染，文档加载完成时可能还没出现：等到目标标签和选中标签
// 各恰好一个再判定。多出来的标签不会随等待消失，直接交回调用方。
// 返回 null 表示等待期间页面转到了登录。
async function settleTabs(page, wanted, timeout) {
  const deadline = Date.now() + timeout;
  let tabs = { matches: [], selected: [] };
  for (;;) {
    tabs = await page.evaluate(tasksTabs, wanted).catch(() => null) ?? tabs;
    const rendered = tabs.matches.length >= 1 && tabs.selected.length >= 1;
    const excess = tabs.matches.length > 1 || tabs.selected.length > 1;
    if (rendered || excess) return tabs;
    if (Date.now() >= deadline) return tabs;
    // 等待期间的登录判定也受同一个时限约束，不会把 12 秒的等待拖长。
    if (await atLogin(page, deadline - Date.now())) return null;
    await new Promise(resolve => setTimeout(resolve, 250));
  }
}

function shapeTasks(view, data) {
  return {
    state: "ok",
    view,
    scope: "first_visible_page",
    records: data.records,
    count: data.records.length,
  };
}

async function readTasks(page, view, timeout = 12000) {
  const wanted = tasksViews[view];
  if (!wanted) return { state: "unknown_view" };
  const route = () => page.evaluate(tasksRoute).catch(() => null);
  let current = await route();
  if (await atLogin(page)) return { state: "login_required" };
  if (!current || current.origin !== tasksOrigin || current.path !== tasksPath) {
    // open 会等单点登录的自动跳转走完，返回值就是是否停在登录页。
    if (await open(page, tasksUrl)) return { state: "login_required" };
    current = await route();
    if (!current || current.origin !== tasksOrigin || current.path !== tasksPath) {
      return { state: "route_unverified" };
    }
  }
  const tabs = await settleTabs(page, wanted, timeout);
  if (!tabs) return { state: "login_required" };
  if (tabs.matches.length !== 1 || tabs.selected.length !== 1) {
    return { state: "tab_unverified", selected: tabs.selected };
  }
  const currentTab = tabs.selected[0];
  if (!Object.hasOwn(tasksEndpoints, wanted) || !Object.hasOwn(tasksEndpoints, currentTab)) {
    return { state: "tab_unverified", selected: tabs.selected };
  }
  const viewOptions = (tab, baseline) => ({
    origin: tasksOrigin, path: tasksPath, wanted: tab, baseline,
    listPath: tasksEndpoints[tab], params: { pageNum: "1" }, emptyText: tasksEmptyText,
    selector: tabs.selector, active: tabs.active,
  });
  // 先等当前选中标签的首屏真实匹配并稳定（零条匹配请求不会通过）。
  const first = await settleTasks(page, viewOptions(currentTab, null), timeout);
  if (first.state !== "ok") return first;
  if (currentTab === wanted) return shapeTasks(view, first);
  // 再采集 documentStarted 与 performance.now()，点目标标签，等这次页面自己的请求。
  const clickGate = await page.evaluate(tasksGate).catch(() => null);
  if (!clickGate) return { state: "stale_unverified" };
  await page.click("css=" + (tabs.selector ?? ".pc-tab-item") + " >> nth=" + tabs.matches[0], { label: "选择" + wanted });
  const settled = await settleTasks(page, viewOptions(wanted, clickGate), timeout);
  if (settled.state !== "ok") return settled;
  return shapeTasks(view, settled);
}

// 选一个属于本任务空间的标签页；用户自己开的不相关标签页一律不碰。
// 返回 null 表示无法确定唯一入口，由调用方给出 tasks_tab_ambiguous。
async function tasksTarget(task, newSpace) {
  const tabs = await task.tabs();
  const serviceTabs = tabs.filter(tab => {
    try {
      const url = new URL(tab.url);
      return url.origin === tasksOrigin || (url.protocol === "https:" && authHosts.includes(url.hostname));
    } catch {
      return false;
    }
  });
  const blank = tabs.length === 1 && tabs[0].url === "about:blank";
  // 新建空间的唯一初始标签是 chrome:，只在页面数也恰为 1 时接受。
  const fresh = newSpace && tabs.length === 1 && (await task.pages()).length === 1;
  let target = serviceTabs.length === 1 ? serviceTabs[0] : null;
  if (!target && !serviceTabs.length && (blank || fresh)) target = tabs[0];
  return target ? { tab: target, open: !serviceTabs.length } : null;
}

async function run() {
  const lookup = await lookupTask(tasksSpace, "tasks_space_missing");
  if (!lookup) return;
  const { task, newSpace } = lookup;
  try {
    const chosen = await tasksTarget(task, newSpace);
    if (!chosen) {
      emit({ state: "tasks_tab_ambiguous", space: task.spaceId, new_space: newSpace });
      return;
    }
    const page = chosen.tab.label ? task.page(chosen.tab.label) : await task.adopt(chosen.tab.page);
    if (chosen.open) await open(page, tasksUrl);
    const outcome = await readTasks(page, input.view);
    if (outcome.state === "login_required") await task.handOff();
    emit({ ...outcome, space: task.spaceId, new_space: newSpace });
  } catch {
    emit({ state: "browser_error", space: task.spaceId, new_space: newSpace });
  }
}

// ---- 我的申请：单条办理状态 ------------------------------------------------

// 正向详情只认学校 InfoPlus 的表单渲染页；签署类入口一律不点。
const appDetailOrigin = "https://infoplus.seu.edu.cn";
const appDetailRoute = "^/infoplus/form/[A-Za-z0-9_-]{1,64}/render$";
const appEsealOrigin = "https://eseal.seu.edu.cn";
const appStatuses = ["已完成", "办理中", "审批中", "处理中", "进行中", "待办理", "已办结", "已撤销", "已终止", "已退回"];
// 卡片上的「查看」入口用一次性标记定位，点击后立即清掉。
const appSelector = 'css=a[data-seu-cli-look="1"]';

// 在已核验的首屏卡片里定位唯一一条匹配，并判定它的正向入口。
// 只读卡片自身的 .name/.source 和 a.btn-look 的可见文本；href 只用于判别
// 入口类型，不返回、不输出。函数体自包含（Ego page.evaluate 不传闭包）。
function appMatch({ origin, path, name, source, esealOrigin, detailOrigin, route }) {
  if (location.origin !== origin) return { state: "origin_unverified" };
  if (location.pathname !== path) return { state: "route_unverified" };
  const text = node => (node?.textContent ?? "").replace(/\s+/g, " ").trim();
  const visible = [...document.querySelectorAll(".list-wrapper > .card")]
    .filter(card => card.getClientRects().length);
  if (!visible.length) return { state: "empty" };
  const matched = visible.filter(card =>
    text(card.querySelector(".name")) === name && text(card.querySelector(".source")) === source);
  if (!matched.length) return { state: "not_found" };
  if (matched.length > 1) return { state: "ambiguous", matches: matched.length };
  for (const stale of document.querySelectorAll("[data-seu-cli-look]")) {
    stale.removeAttribute("data-seu-cli-look");
  }
  const entries = [...matched[0].querySelectorAll("a.btn-look")]
    .filter(node => node.getClientRects().length && text(node) === "查看");
  if (entries.length !== 1) return { state: "entry_unverified" };
  let url;
  try { url = new URL(entries[0].getAttribute("href") ?? "", location.href); }
  catch { return { state: "entry_unverified" }; }
  // 电子签章的签署入口不是办理状态查询，直接拒绝且不点击。
  if (url.origin === esealOrigin && url.pathname.startsWith("/sign/")) {
    return { state: "unsupported_provider", provider: "eseal" };
  }
  const task = url.searchParams.getAll("task");
  if (url.origin !== detailOrigin || !new RegExp(route).test(url.pathname) || task.length !== 1 || !task[0]) {
    return { state: "entry_unverified" };
  }
  entries[0].setAttribute("data-seu-cli-look", "1");
  return { state: "found", path: url.pathname, task: task[0] };
}

// 匹配链接实例后，只读详情壳层状态。列表标题与表单标题可能不同。
function appDetail({ origin, path, task, statuses }) {
  const url = new URL(location.href);
  const instance = url.searchParams.getAll("task");
  if (url.origin !== origin || url.pathname !== path || instance.length !== 1 || instance[0] !== task) {
    return { state: "detail_unverified" };
  }
  const spans = [...document.querySelectorAll(".formTop .form_top_t > span")]
    .filter(node => node.getClientRects().length);
  if (spans.length !== 1) return { state: "status_unverified" };
  const label = spans[0].textContent.replace(/\s+/g, " ").trim();
  const parts = /^(.*)\(([^()]*)\)$/.exec(label);
  if (!parts || !parts[1].trim()) return { state: "status_unverified" };
  const seen = parts[2].trim();
  if (!statuses.includes(seen)) return { state: "status_unverified" };
  return { state: "ok", status: seen };
}

function appClear() {
  for (const node of document.querySelectorAll("[data-seu-cli-look]")) {
    node.removeAttribute("data-seu-cli-look");
  }
}

// 详情页连续两次读到相同结果才认为稳定；登录页优先判定。
async function settleApplicationDetail(page, options, timeout = 12000) {
  const deadline = Date.now() + timeout;
  let previous = null;
  let last = null;
  while (Date.now() < deadline) {
    if (await atLogin(page)) return { state: "login_required" };
    const view = await page.evaluate(appDetail, options).catch(() => null);
    if (view) last = view;
    if (view?.state === "ok") {
      const signature = JSON.stringify(view);
      if (signature === previous) return view;
      previous = signature;
    } else {
      previous = null;
    }
    await new Promise(resolve => setTimeout(resolve, 250));
  }
  return last ?? { state: "detail_unverified" };
}

async function readApplication(task, page, name, source) {
  const list = await readTasks(page, "applications");
  if (list.state !== "ok") return list;
  if (list.scope !== "first_visible_page") return { state: "stale_unverified" };
  const records = list.records ?? [];
  // 首屏没有任何可见卡片：分类清晰的空列表。
  if (!records.length) return { state: "empty", name, source, scope: "first_visible_page", count: 0 };
  const hits = records.filter(record => record.name === name && record.source === source);
  if (!hits.length) return { state: "not_found", name, source };
  if (hits.length > 1) return { state: "ambiguous", name, source, matches: hits.length };
  const match = await page.evaluate(appMatch, {
    origin: tasksOrigin, path: tasksPath, name, source,
    esealOrigin: appEsealOrigin, detailOrigin: appDetailOrigin, route: appDetailRoute,
  }).catch(() => null);
  if (!match) return { state: "stale_unverified" };
  if (match.state !== "found") {
    // 列表与页面不一致说明首屏又变了，不能按旧记录下结论。
    if (["empty", "not_found", "ambiguous"].includes(match.state)) {
      return { state: "stale_unverified" };
    }
    return match;
  }
  const pending = page.waitForEvent("popup", { timeout: 10000 }).catch(() => null);
  let receipt;
  try {
    receipt = await page.click(appSelector, { label: "查看申请详情" });
  } finally {
    await page.evaluate(appClear).catch(() => {});
  }
  // target=blank 实测会开新标签；没有弹窗时回落到当前标签页，由详情校验自己确认路由。
  let opened = receipt?.popups?.[0] ? task.page(receipt.popups[0].label) : await pending;
  if (!opened) {
    const matching = (await task.tabs()).filter(tab => {
      try {
        const url = new URL(tab.url);
        return tab.label && url.origin === appDetailOrigin && url.pathname === match.path &&
          url.searchParams.get("task") === match.task;
      } catch { return false; }
    });
    if (matching.length === 1) opened = task.page(matching[0].label);
  }
  const detail = opened ?? page;
  const outcome = await settleApplicationDetail(detail, {
    origin: appDetailOrigin, path: match.path, task: match.task, statuses: appStatuses,
  });
  if (outcome.state !== "ok") return outcome;
  return { state: "ok", name, source, status: outcome.status, scope: "first_visible_page" };
}

async function runApplication() {
  const lookup = await lookupTask(tasksSpace, "tasks_space_missing");
  if (!lookup) return;
  const { task, newSpace } = lookup;
  try {
    const chosen = await tasksTarget(task, newSpace);
    if (!chosen) {
      emit({ state: "tasks_tab_ambiguous", space: task.spaceId, new_space: newSpace });
      return;
    }
    const page = chosen.tab.label ? task.page(chosen.tab.label) : await task.adopt(chosen.tab.page);
    if (chosen.open) await open(page, tasksUrl);
    const outcome = await readApplication(task, page, input.name, input.source);
    if (outcome.state === "login_required") await task.handOff();
    emit({ ...outcome, space: task.spaceId, new_space: newSpace });
  } catch {
    emit({ state: "browser_error", space: task.spaceId, new_space: newSpace });
  }
}

// 「申请状态」入口复用本文件的读取函数并自带入口；其余调用仍是待办列表。
if (input.entry === "application") {
  try { await runApplication(); }
  catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }
} else {
  try { await run(); }
  catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }
}

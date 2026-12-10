// 本科教务 eHall 只读查询（课表 wdkb / 成绩 cjcx / 考试 studentWdksapApp）。
// 仅走门户只读授权接口 shell.serviceShow，不调用任何写接口，授权 URL 绝不离开浏览器上下文。

const undergradPortalOrigin = "https://i.seu.edu.cn";
const undergradPortal = undergradPortalOrigin + "/";
const undergradServices = Object.freeze({
  timetable: { name: "我的课表", wid: "831556292223983616", app: "wdkb", space: "东南大学本科课表查询" },
  grades: { name: "成绩查询", wid: "831556292710522880", app: "cjcx", space: "东南大学本科成绩查询" },
  exams: { name: "我的考试安排", wid: "831556329574260736", app: "studentWdksapApp", space: "东南大学本科考试查询" },
});

let undergradGrantWait = 15000;
let undergradGrantPoll = 400;
let undergradAppWait = 12000;

async function undergradPortalGrant(page, service) {
  const deadline = Date.now() + undergradGrantWait;
  let lastState = "portal_frame_missing";
  for (;;) {
    const probe = await page.evaluate(async ({ portalOrigin, service }) => {
      if (location.origin !== portalOrigin) return { state: "pending", stage: "portal_frame_missing" };
      const frames = [
        document.querySelector("#template-container"),
        ...document.querySelectorAll("iframe"),
      ].filter(Boolean);
      const frame = frames.find(candidate => {
        try {
          return typeof candidate.contentWindow?.shell?.serviceShow === "function";
        } catch {
          return false;
        }
      });
      if (!frame) return { state: "pending", stage: "portal_frame_missing" };
      try {
        const reply = await frame.contentWindow.shell.serviceShow({ params: { serviceId: service.wid, isMobile: 0 } });
        const body = Array.isArray(reply) ? reply[0] : reply;
        if (!body || (body.errcode !== "0" && body.errcode !== 0)) {
          return { state: "permission_denied" };
        }
        const grants = body.data?.grantData;
        if (!Array.isArray(grants) || grants.length === 0) {
          return { state: "permission_denied" };
        }
        const target = grants[0]?.serviceUrl;
        if (!target) return { state: "grant_unverified" };
        return { state: "ok", target };
      } catch {
        return { state: "grant_unverified" };
      }
    }, { portalOrigin: undergradPortalOrigin, service }).catch(() => null);
    if (probe && typeof probe === "object" && typeof probe.state === "string") {
      if (probe.state !== "pending") return probe;
      if (typeof probe.stage === "string") lastState = probe.stage;
    }
    if (Date.now() >= deadline) return { state: lastState };
    await new Promise(resolve => setTimeout(resolve, undergradGrantPoll));
  }
}

async function undergradAppSettle(page) {
  const deadline = Date.now() + undergradAppWait;
  for (;;) {
    const view = await page.evaluate(() => ({
      origin: location.origin,
      loaded: document.readyState === "complete",
    })).catch(() => null);
    if (view && view.origin.includes("ehall.seu.edu.cn") && view.loaded) return true;
    if (Date.now() >= deadline) return false;
    await new Promise(resolve => setTimeout(resolve, undergradGrantPoll));
  }
}

async function undergradDetectLevel(page) {
  return page.evaluate(async () => {
    try {
      const resp = await fetch("https://i.seu.edu.cn/getLoginUser", { credentials: "include" });
      if (!resp.ok) return "";
      const body = await resp.json();
      return String(body?.data?.categoryName || "");
    } catch {
      return "";
    }
  });
}

async function undergradCollectInPage(page, kind, service, options) {
  return page.evaluate(async ({ kind, app, termOpt, weekOpt }) => {
    const request = async (path, body = "") => {
      const response = await fetch(path, {
        method: "POST",
        credentials: "include",
        headers: {
          "Content-Type": "application/x-www-form-urlencoded; charset=UTF-8",
          "X-Requested-With": "XMLHttpRequest",
        },
        body,
      });
      if (!response.ok) throw new Error("request");
      return response.json();
    };
    const pickRows = (reply, key) => {
      const rows = reply?.datas?.[key]?.rows;
      if (!Array.isArray(rows)) throw new Error("rows");
      return rows;
    };
    const base = "/jwapp/sys/" + app + "/modules/";
    try {
      if (kind === "timetable") {
        const termRows = pickRows(await request(base + "jshkcb/dqxnxq.do"), "dqxnxq");
        const term = termOpt || termRows[0]?.DM || "";
        if (!term) return { state: "timetable_unverified" };
        const parts = term.split("-");
        const xn = parts.length >= 2 ? parts[0] + "-" + parts[1] : term;
        const xq = parts.length >= 3 ? parts[2] : term.slice(-1);
        const today = new Date().toISOString().slice(0, 10);
        const weekReply = await request(
          base + "jshkcb/dqzc.do",
          `XN=${encodeURIComponent(xn)}&XQ=${encodeURIComponent(xq)}&RQ=${encodeURIComponent(today)}`,
        );
        const currentWeek = Number(pickRows(weekReply, "dqzc")[0]?.ZC || 0);
        const queryWeek = Number(weekOpt || currentWeek);
        const query = queryWeek > 0
          ? `*order=%2BKSJC&XNXQDM=${encodeURIComponent(term)}&SKZC=${queryWeek}`
          : `*order=%2BKSJC&XNXQDM=${encodeURIComponent(term)}`;
        const courses = pickRows(
          await request(base + "xskcb/xskcb.do", query),
          "xskcb",
        ).map(row => ({
          course_name: row.KCM || "",
          course_code: row.KCH || "",
          teacher: row.SKJS || "",
          location: row.JASMC || "",
          weekday: Number(row.SKXQ || 0),
          start_section: Number(row.KSJC || 0),
          end_section: Number(row.JSJC || 0),
          weeks_text: row.ZCMC || "",
          class_id: row.JXBID || "",
        }));
        return { state: "ok", level: "undergrad", term, current_week: currentWeek, query_week: queryWeek, courses };
      }
      if (kind === "grades") {
        const query = termOpt
          ? `querySetting=${encodeURIComponent(JSON.stringify([{ name: "XNXQDM", value: termOpt, linkOpt: "and", builder: "m_value_equal" }]))}&pageSize=500&pageNumber=1`
          : "pageSize=500&pageNumber=1";
        const rows = pickRows(await request(base + "cjcx/xscjcx.do", query), "xscjcx");
        const courses = rows.map(row => ({
          term: row.XNXQDM_DISPLAY || row.XNXQDM || "",
          course_name: row.KCM || "",
          course_code: row.KCH || "",
          credits: Number(row.XF || 0),
          score: row.ZCJ ?? "",
          grade_level: row.DJCJMC || "",
          course_nature: row.KCXZDM_DISPLAY || "",
          course_category: row.KCLBDM_DISPLAY || "",
          study_mode: row.CXCKDM_DISPLAY || "",
          passed: String(row.SFJG_DISPLAY || "").includes("合格") || String(row.SFJG || "") === "1",
        }));
        const earned = courses.filter(c => c.passed).reduce((sum, c) => sum + c.credits, 0);
        return { state: "ok", level: "undergrad", term: termOpt || "", courses, credit_summary: { earned_credits: earned } };
      }
      if (kind === "exams") {
        let term = termOpt || "";
        if (!term) {
          try {
            const termRows = pickRows(await request(base + "wdksap/dqxnxq.do"), "dqxnxq");
            term = termRows[0]?.DM || "";
          } catch {}
        }
        const rows = pickRows(await request(base + "wdksap/wdksap.do", `XNXQDM=${encodeURIComponent(term)}`), "wdksap");
        const exams = rows.map(row => ({
          course_name: row.KCM || "",
          course_code: row.KCH || "",
          exam_name: row.KSMC || "",
          date: row.KSRQ || "",
          time: row.KSSJMS || "",
          location: row.JASMC || "",
          seat: row.ZWH || "",
          teacher: row.ZJJSXM || "",
          credits: Number(row.XF || 0),
        }));
        return { state: "ok", level: "undergrad", term, exams };
      }
      return { state: kind + "_unverified" };
    } catch {
      return { state: kind + "_unverified" };
    }
  }, { kind, app: service.app, termOpt: options.term || "", weekOpt: Number(options.week || 0) });
}

async function runUndergradAcademic() {
  const kind = input.kind;
  const service = undergradServices[kind];
  if (!service) {
    emit({ state: (kind || "academic") + "_unverified", space: input.space ?? null, new_space: false });
    return;
  }
  const lookup = await lookupTask(service.space, kind + "_space_missing");
  if (!lookup) return;
  const { task, newSpace } = lookup;
  const page = task.page();
  if (!page) {
    emit({ state: "browser_error", space: task.spaceId, new_space: newSpace });
    return;
  }
  if (await open(page, undergradPortal)) {
    await task.handOff();
    emit({ state: "login_required", service: service.name, portal: undergradPortal, space: task.spaceId, new_space: newSpace });
    return;
  }
  if (input.level === "auto") {
    const category = await undergradDetectLevel(page);
    if (category && !category.includes("本科") && /(研究|硕士|博士)/.test(category)) {
      emit({ state: "level_mismatch", detected: "grad", space: task.spaceId, new_space: newSpace });
      return;
    }
  }
  const grant = await undergradPortalGrant(page, service);
  if (grant.state !== "ok") {
    emit({ state: kind + "_unverified", reason: grant.state, space: task.spaceId, new_space: newSpace });
    return;
  }
  if (await open(page, grant.target)) {
    await task.handOff();
    emit({ state: "login_required", service: service.name, portal: undergradPortal, space: task.spaceId, new_space: newSpace });
    return;
  }
  await undergradAppSettle(page);
  const collected = await undergradCollectInPage(page, kind, service, input).catch(() => null);
  if (!collected) {
    emit({ state: "browser_error", space: task.spaceId, new_space: newSpace });
    return;
  }
  emit({ ...collected, space: task.spaceId, new_space: newSpace });
}

try { await runUndergradAcademic(); }
catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }

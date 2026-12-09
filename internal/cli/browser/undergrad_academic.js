// 本科教务 eHall 只读查询（课表 wdkb / 成绩 cjcx / 考试 studentWdksapApp）。
// 仅走门户只读授权接口 shell.serviceShow，不调用任何写接口，授权 URL 绝不离开浏览器上下文。

const undergradPortalOrigin = "https://i.seu.edu.cn";
const undergradPortal = undergradPortalOrigin + "/";
const undergradServices = Object.freeze({
  timetable: { name: "我的课表", wid: "831556292223983616", app: "wdkb", space: "东南大学本科课表查询" },
  grades: { name: "成绩查询", wid: "831556292710522880", app: "cjcx", space: "东南大学本科成绩查询" },
  exams: { name: "我的考试安排", wid: "831556329574260736", app: "studentWdksapApp", space: "东南大学本科考试查询" },
});

async function undergradPortalGrant(page, service) {
  return page.evaluate(async ({ portalOrigin, service }) => {
    if (location.origin !== portalOrigin) return { state: "portal_frame_missing" };
    const frames = [...document.querySelectorAll("iframe")];
    const frame = frames.find(candidate => {
      try {
        return candidate.contentDocument?.body?.innerText?.includes(service.name) &&
          typeof candidate.contentWindow?.shell?.serviceShow === "function";
      } catch {
        return false;
      }
    });
    if (!frame) return { state: "portal_frame_missing" };
    let root = null;
    try { root = frame.contentDocument.querySelector("#app")?.__vue__; } catch {}
    let entry = null;
    const walk = (value, depth = 0) => {
      if (!value || typeof value !== "object" || depth > 8 || entry) return;
      if (Array.isArray(value)) return value.forEach(item => walk(item, depth + 1));
      if (String(value.serviceWid) === service.wid) { entry = value; return; }
      Object.values(value).forEach(item => walk(item, depth + 1));
    };
    walk(root);
    if (!entry || String(entry.permission) !== "true") return { state: "permission_denied" };
    try {
      const reply = await frame.contentWindow.shell.serviceShow({ params: { serviceId: service.wid, isMobile: 0 } });
      const body = Array.isArray(reply) ? reply[0] : reply;
      if (!body || (body.errcode !== "0" && body.errcode !== 0) || !Array.isArray(body.data?.grantData) || body.data.grantData.length !== 1) {
        return { state: "grant_unverified" };
      }
      const target = body.data.grantData[0]?.serviceUrl;
      if (!target) return { state: "grant_unverified" };
      return { state: "ok", target };
    } catch {
      return { state: "grant_unverified" };
    }
  }, { portalOrigin: undergradPortalOrigin, service });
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
        const courses = pickRows(
          await request(base + "xskcb/xskcb.do", `*order=%2BKSJC&XNXQDM=${encodeURIComponent(term)}&SKZC=${queryWeek}`),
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
  const opened = await openTask(service.space);
  if (opened.blocked) {
    emit(opened.blocked);
    return;
  }
  const { task, newSpace } = opened;
  const picked = await pickPage(task);
  if (picked.blocked) {
    emit({ ...picked.blocked, space: task.spaceId, new_space: newSpace });
    return;
  }
  if (await open(picked.page, undergradPortal)) {
    await task.handOff();
    emit({ state: "login_required", service: service.name, portal: undergradPortal, space: task.spaceId, new_space: newSpace });
    return;
  }
  if (input.level === "auto") {
    const category = await undergradDetectLevel(picked.page);
    if (category && !category.includes("本科") && /(研究|硕士|博士)/.test(category)) {
      emit({ state: "level_mismatch", detected: "grad", space: task.spaceId, new_space: newSpace });
      return;
    }
  }
  const grant = await undergradPortalGrant(picked.page, service);
  if (grant.state !== "ok") {
    emit({ state: kind + "_unverified", reason: grant.state, space: task.spaceId, new_space: newSpace });
    return;
  }
  if (await open(picked.page, grant.target)) {
    await task.handOff();
    emit({ state: "login_required", service: service.name, portal: undergradPortal, space: task.spaceId, new_space: newSpace });
    return;
  }
  await picked.page.waitForTimeout(1200);
  const collected = await undergradCollectInPage(picked.page, kind, service, input).catch(() => null);
  if (!collected) {
    emit({ state: "browser_error", space: task.spaceId, new_space: newSpace });
    return;
  }
  emit({ ...collected, space: task.spaceId, new_space: newSpace });
}

try { await runUndergradAcademic(); }
catch { emit({ state: "browser_error", space: input.space ?? null, new_space: false }); }

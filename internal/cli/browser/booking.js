// Booking writes are intentionally isolated from the read-only service scripts.
// Sports booking & cancellation use verified GraphQL contracts on dndxyyg.seu.edu.cn
// only when request.confirm === true; library & activities stay fail-closed.

const request = input.request || {};
const portalByService = {
  "图书馆研修间": { origin: "https://libic.seu.edu.cn", url: "https://libic.seu.edu.cn/ic-web/reserve" },
  "体育场馆": { origin: "https://dndxyyg.seu.edu.cn", url: "https://dndxyyg.seu.edu.cn/yy-sys/pc/home" },
  "第二课堂活动": { origin: "https://dekt.seu.edu.cn", url: "https://dekt.seu.edu.cn/zhtw/" },
};

async function runSportsBookingInPage(req) {
  if (location.origin !== "https://dndxyyg.seu.edu.cn") {
    return { state: "booking_unverified", reason: "origin_mismatch" };
  }
  let oidc = null;
  for (let i = 0; i < localStorage.length; i++) {
    const key = localStorage.key(i);
    if (key && key.startsWith("oidc.user:")) {
      try {
        const parsed = JSON.parse(localStorage.getItem(key) || "null");
        if (parsed && parsed.access_token) {
          oidc = parsed;
          break;
        }
      } catch {}
    }
  }
  if (!oidc || !oidc.access_token) {
    return { state: "login_required" };
  }

  const gql = async (query, variables) => {
    const resp = await fetch("/bus/graphql/apps_yy_sys", {
      method: "POST",
      credentials: "include",
      headers: {
        "Content-Type": "application/json",
        Authorization: "Bearer " + oidc.access_token,
      },
      body: JSON.stringify({ query, variables }),
    });
    if (resp.status === 401 || resp.status === 403) {
      return { __auth: true };
    }
    if (!resp.ok) {
      return { __httpError: resp.status };
    }
    return resp.json();
  };

  if (req.action === "cancel") {
    const id = String(req.id || "").trim();
    if (!id) {
      return { state: "booking_unverified", reason: "missing_id" };
    }
    const cancelMutation = `mutation updateAppointmentInformationState($id: ID!, $state: String!, $reason: String, $dataSource: String) {
      updateAppointmentInformationState(id: $id, state: $state, reason: $reason, dataSource: $dataSource) {
        errcode
        msg
      }
    }`;
    const reply = await gql(cancelMutation, {
      id,
      state: "1",
      reason: req.reason || "用户取消",
      dataSource: "1",
    });
    if (reply.__auth) return { state: "login_required" };
    const out = reply?.data?.updateAppointmentInformationState;
    if (!out) return { state: "booking_unverified", reason: "cancel_no_data" };
    if (String(out.errcode ?? "") === "0") {
      return { state: "cancelled", appointment_id: id };
    }
    return {
      state: "booking_unverified",
      reason: "cancel_rejected",
      messages: out.msg ? [String(out.msg)] : [],
    };
  }

  if (req.action !== "book") {
    return { state: "booking_unverified" };
  }

  const norm = value => String(value ?? "").replace(/\s+/g, " ").trim();
  const wanted = norm(req.resource);
  const resQuery = `query findResourcesAllByAccount($typeId: String, $item_name: [String], $filter: ResourcesFilterMap) {
    findResourcesAllByAccount(typeId: $typeId, item_name: $item_name, filter: $filter) {
      id
      resources_name
    }
  }`;
  const resReply = await gql(resQuery, {
    typeId: "",
    item_name: [],
    filter: { building_code: { eq: "" }, campus_code: { eq: "" }, floor_code: { eq: "" } },
  });
  if (resReply.__auth) return { state: "login_required" };
  const list = Array.isArray(resReply?.data?.findResourcesAllByAccount) ? resReply.data.findResourcesAllByAccount : [];
  const resource = list.find(node => node && (String(node.id) === wanted || norm(node.resources_name) === wanted));
  if (!resource) {
    return { state: "slot_unavailable", reason: "resource_not_found" };
  }

  const dateParts = String(req.date || "").split("-").map(Number);
  if (dateParts.length !== 3 || dateParts.some(Number.isNaN)) {
    return { state: "booking_unverified", reason: "invalid_date" };
  }
  const dateMillis = Date.UTC(dateParts[0], dateParts[1] - 1, dateParts[2], 4, 0, 0);
  const slotQuery = `query findResourcesTimeSlotByResourcesIdAndDate($resourcesId: String!, $date: Date!) {
    findResourcesTimeSlotByResourcesIdAndDate(resourcesId: $resourcesId, date: $date) {
      id
      kssj
      jssj
      canAppointmentNumber
    }
  }`;
  const slotReply = await gql(slotQuery, { resourcesId: String(resource.id), date: dateMillis });
  if (slotReply.__auth) return { state: "login_required" };
  const slots = Array.isArray(slotReply?.data?.findResourcesTimeSlotByResourcesIdAndDate)
    ? slotReply.data.findResourcesTimeSlotByResourcesIdAndDate
    : [];
  const matchedSlots = slots.filter(slot => {
    const s = String(slot?.kssj || "").slice(0, 5);
    const e = String(slot?.jssj || "").slice(0, 5);
    return s >= req.start && e <= req.end;
  });
  const timeSlotIdList = matchedSlots.map(slot => String(slot.id)).filter(Boolean);
  if (timeSlotIdList.length === 0) {
    return { state: "slot_unavailable", reason: "slot_not_found" };
  }

  const capQuery = `query checkResourceTimeSlotCapacity($resourceId: String, $bookDate: String, $timeSlotIdList: [String], $bookStartTime: String, $bookEndTime: String) {
    checkResourceTimeSlotCapacity(resourceId: $resourceId, bookDate: $bookDate, timeSlotIdList: $timeSlotIdList, bookStartTime: $bookStartTime, bookEndTime: $bookEndTime) {
      code
      messages
    }
  }`;
  const capReply = await gql(capQuery, {
    resourceId: String(resource.id),
    bookDate: req.date,
    timeSlotIdList,
    bookStartTime: req.start,
    bookEndTime: req.end,
  });
  if (capReply.__auth) return { state: "login_required" };
  const cap = capReply?.data?.checkResourceTimeSlotCapacity;
  if (!cap) return { state: "booking_unverified", reason: "capacity_check_failed" };
  if (String(cap.code) === "1") {
    return { state: "slot_unavailable", messages: Array.isArray(cap.messages) ? cap.messages : [] };
  }
  if (String(cap.code) !== "0") {
    return {
      state: "booking_unverified",
      reason: "capacity_check_failed",
      messages: Array.isArray(cap.messages) ? cap.messages : [],
    };
  }

  const profile = oidc.profile || {};
  const account = String(profile.account || profile.userCode || profile.loginName || "");
  const userName = String(profile.name || profile.userName || "");
  const deptCode = String(profile.deptCode || "");

  const saveMutation = `mutation saveAppointmentInformationAll($model: InputAppointmentInformation!, $timeSlotIdList: [String]) {
    saveAppointmentInformationAll(model: $model, timeSlotIdList: $timeSlotIdList) {
      code
      name
      messages
      ids
      appointmentId
      processURL
      auditStatus
    }
  }`;
  const saveReply = await gql(saveMutation, {
    timeSlotIdList,
    model: {
      created_user: account,
      created_user_name: userName,
      appointment_user: account,
      appointment_user_name: userName,
      state: "0",
      resources_id: String(resource.id),
      dept_code: deptCode,
      appointment_date: dateMillis,
      start_time: req.start,
      end_time: req.end,
      theme: req.title || "",
      remark: req.reason || "",
      appointmentParticipantList: [{
        participant_id: account,
        participant_name: userName,
        participant_dept_id: deptCode,
        operate_user_id: account,
        operate_user_name: userName,
      }],
      appointmentCollectionList: [],
    },
  });
  if (saveReply.__auth) return { state: "login_required" };
  const res = saveReply?.data?.saveAppointmentInformationAll;
  if (!res) return { state: "booking_unverified", reason: "save_no_data" };
  const code = String(res.code ?? "");
  const messages = Array.isArray(res.messages) ? res.messages.map(String) : [];
  if (code === "0" || code === "2" || code === "9") {
    return {
      state: "booked",
      appointment_id: String(res.appointmentId || (Array.isArray(res.ids) && res.ids[0]) || ""),
      audit_status: String(res.auditStatus || ""),
      needs_followup: Boolean(res.processURL),
      messages,
    };
  }
  const msgText = messages.join(" ");
  if (/验证码|captcha/i.test(msgText)) {
    return { state: "captcha_required", messages };
  }
  if (/约满|不可约|已被预约|冲突|容量/.test(msgText)) {
    return { state: "slot_unavailable", messages };
  }
  return { state: "booking_unverified", reason: "save_rejected_" + code, messages };
}

const portal = portalByService[request.service];
if (!request.confirm || !portal || !["book", "cancel"].includes(request.action)) {
  console.log('SEU_CLI_RESULT {"state":"booking_unverified"}');
} else {
  const lookup = await lookupTask("booking-" + request.service, "booking_space_missing");
  if (lookup) {
    const { task, newSpace } = lookup;
    try {
      const pages = await task.pages();
      const page = pages[0] ?? await task.adopt((await task.tabs())[0].page);
      const needsLogin = await open(page, portal.url);
      if (needsLogin || await atLogin(page)) {
        await task.handOff();
        console.log("SEU_CLI_RESULT " + JSON.stringify({ state: "login_required", new_space: newSpace, space: task.spaceId }));
      } else if (request.service === "体育场馆") {
        const outcome = await page.evaluate(runSportsBookingInPage, request).catch(() => null);
        if (!outcome || typeof outcome !== "object") {
          console.log("SEU_CLI_RESULT " + JSON.stringify({ state: "booking_unverified", new_space: newSpace, space: task.spaceId }));
        } else {
          if (outcome.state === "login_required" || outcome.state === "captcha_required") {
            await task.handOff();
          }
          console.log("SEU_CLI_RESULT " + JSON.stringify({ ...outcome, new_space: newSpace, space: task.spaceId }));
        }
      } else {
        console.log("SEU_CLI_RESULT " + JSON.stringify({ state: "booking_unverified", new_space: newSpace, space: task.spaceId }));
      }
    } catch {
      console.log("SEU_CLI_RESULT " + JSON.stringify({ state: "booking_unverified", new_space: newSpace, space: task.spaceId }));
    }
  }
}

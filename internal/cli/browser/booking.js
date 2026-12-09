// Booking writes are intentionally isolated from the read-only service scripts.
// The inspected portals expose no verified booking mutation contract yet, so this
// entry point fails closed instead of guessing an endpoint or claiming success.
const request = input.request || {};
const portalByService = {
  "图书馆研修间": { origin: "https://libic.seu.edu.cn", url: "https://libic.seu.edu.cn/ic-web/reserve" },
  "体育场馆": { origin: "https://dndxyyg.seu.edu.cn", url: "https://dndxyyg.seu.edu.cn/yy-sys/pc/home" },
  "第二课堂活动": { origin: "https://dekt.seu.edu.cn", url: "https://dekt.seu.edu.cn/zhtw/" },
};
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
      } else {
        console.log("SEU_CLI_RESULT " + JSON.stringify({ state: "booking_unverified", new_space: newSpace, space: task.spaceId }));
      }
    } catch {
      console.log("SEU_CLI_RESULT " + JSON.stringify({ state: "booking_unverified", new_space: newSpace, space: task.spaceId }));
    }
  }
}

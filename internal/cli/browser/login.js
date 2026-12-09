// 统一认证登录、只读会话检查、收掉任务空间。
// 由 Go 侧拼在 campus.js 之后交给 ego-browser nodejs 执行：登录判定（signOnView / atLogin）、
// 单点登录时限（signOnTimeout / signOnSettle / signOnPoll）、认证域名（authHosts）、
// 任务空间状态机（findSpace / decideSpace）、进度上报（announce）和结果输出（emit）
// 全部复用 campus.js 的共享实现，这里只留登录/会话/收尾自己的流程。
// input.action: "login"（交给用户登录）| "auto"（钥匙串凭据自动登录）| "session"（只读检查）| "logout"（收掉空间）
// 口令只在页面里填写：不写标准输出、不进命令行参数、不进日志。

const childProcess = await import("node:child_process");

const loginUrl = "https://auth.seu.edu.cn/dist/#/dist/main/login?service=https%3A%2F%2Fi.seu.edu.cn%2Flogin";
const probeUrl = "https://i.seu.edu.cn/";
const accountSelector = 'input[placeholder="一卡通号/唯一ID"]';
const passwordSelector = 'input[placeholder="请输入密码"]';
const captchaSelector = 'input[placeholder="请输入验证码"]';
const submitSelector = 'button:has-text("登 录")';
const spaceName = input.name || "东南大学统一认证登录";
// seu-cli 自己建的校园空间都以这个前缀命名：只读检查和收尾只碰这些空间。
const campusSpacePrefix = "东南大学";

// 口令只存在这个数组里，用来把任何意外带出来的文本抹掉。
const secrets = [];
// 错误文本里常带地址（playwright 会写成 navigating to "https://i.seu.edu.cn/?ticket=ST-…"）：
// 查询串和 hash 里可能是一次性凭据（统一认证的 ticket、网关的令牌），一律截掉，只留域名和路径。
const withoutCredentials = text => String(text ?? "").replace(/https?:\/\/[^\s"'<>)\]]+/g, url => url.split(/[?#]/)[0]);
const scrub = text => secrets
  .reduce((out, secret) => (secret ? out.split(secret).join("[redacted]") : out), withoutCredentials(text))
  .slice(0, 200);

// 自包含（page.evaluate / waitForFunction 不传闭包，所以不能引用 authHosts）：认证域名和本校域名之外一律不算已登录。
// VPN 网关（vpn.seu.edu.cn）虽然是本校域名、页面上也可能没有密码框，但停在那里说明还没进到门户，不算已登录。
// 本校域名只认裸域和它的子域：notseu.edu.cn 这类只是结尾相同的域名不算。
function loggedIn() {
  const blocked = ["auth.seu.edu.cn", "newids.seu.edu.cn", "ids.seu.edu.cn", "vpn.seu.edu.cn"];
  if (blocked.includes(location.hostname)) return false;
  if (location.hostname !== "seu.edu.cn" && !location.hostname.endsWith(".seu.edu.cn")) return false;
  return !document.querySelector('input[type="password"]');
}

// 选择器由调用方传进来：page.evaluate 不传闭包，函数体必须自包含。
function captchaVisible(selector) {
  const field = document.querySelector(selector);
  return !!field && field.getClientRects().length > 0;
}

function clickSubmit() {
  const button = [...document.querySelectorAll("button")]
    .find(item => item.innerText.replace(/\s+/g, "") === "登录");
  if (button) button.click();
  return !!button;
}

// 落点只作为证据：查询串和 hash 里可能带 ticket、网关令牌之类的一次性凭据，不进结果。
function pageWhere() {
  return { host: location.hostname, url: location.href.split(/[?#]/)[0] };
}

function pageText() {
  return (document.body && document.body.innerText) || "";
}

// session / logout 只读：只看空间归谁，不新建、不接管、不认领。
// decideSpace 的动作（create / takeover / claim / reuse）是给要动空间的命令用的，
// 而且它给出的 blocked 状态名（login_pending / resume_required）不是只读路径要报的那两个，
// 所以这两条路径只复用 campus.js 的 findSpace，所有权仍由这三个谓词自己判。
const isHandedOff = space => space?.ownership === "agentDelegatedToUser";
const isUserOwned = space => space?.ownership === "user";
const isOurs = space => !isHandedOff(space) && !isUserOwned(space);

// 只挑一个能确定的标签页：本校或认证域名的标签唯一时用它；只有一个空白标签时用它；
// 其它情况一律不猜，交给调用方报 no_page。
function pickTab(tabs) {
  const campus = tabs.filter(tab => {
    try {
      // 与 loggedIn 同一口径：只认裸域和它的子域，notseu.edu.cn 这类只是结尾相同的不算本校。
      const host = new URL(tab.url).hostname;
      return host === "seu.edu.cn" || host.endsWith(".seu.edu.cn");
    } catch {
      return false;
    }
  });
  if (campus.length === 1) return campus[0];
  const blank = tabs.filter(tab => ["", "about:blank", "chrome:"].includes(tab.url));
  if (!campus.length && blank.length === 1) return blank[0];
  if (!campus.length && tabs.length === 1) return tabs[0];
  return null;
}

async function openPage(task) {
  const tabs = await task.tabs();
  const tab = pickTab(tabs ?? []);
  if (!tab) return null;
  return tab.label ? task.page(tab.label) : await task.adopt(tab.page);
}

// 把空间交回用户：交回之后这个空间不再由本次调用收掉，所以再报一次进度且 new_space 置 false。
async function handBack(task) {
  try {
    await task.handOff();
  } catch {
    // 交回失败也照样如实报告状态，不吞掉错误。
  }
  announce(task, false);
}

// 钥匙串凭据只在本机读取：security 的参数里只有条目名，口令只进内存。
// input.security 只为测试替换可执行文件，正式调用走 PATH 里的 security。
function readKeychain(service) {
	if (typeof privateCredential !== "undefined" && (privateCredential.state || privateCredential.password)) {
		const credential = privateCredential;
		if (credential.state) return credential;
		if (credential.password) secrets.push(credential.password);
    return credential;
  }
  if (input.security) return readMacCredential(service);
  if (process.platform === "win32") return readWindowsCredential(service);
  if (process.platform === "linux") return readLinuxCredential(service);
  return readMacCredential(service);
}

function readMacCredential(service) {
  const security = input.security || "security";
  const read = args => childProcess.execFileSync(security, ["find-generic-password", "-s", service, ...args], {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
  });
  let attributes;
  try {
    attributes = read([]);
  } catch (error) {
    if (error?.code === "ENOENT") return { state: "credential_unreadable", reason: "keychain_tool_missing" };
    return { state: "credential_missing" };
  }
  const account = /"acct"<blob>="([^"]*)"/.exec(attributes)?.[1] ?? "";
  let password;
  try {
    password = read(["-w"]).trim();
  } catch (error) {
    if (error?.code === "ENOENT") return { state: "credential_unreadable", reason: "keychain_tool_missing" };
    return { state: "credential_unreadable", reason: "password_unreadable" };
  }
  if (!account) return { state: "credential_unreadable", reason: "account_missing" };
  if (!password) return { state: "credential_unreadable", reason: "password_empty" };
  secrets.push(password);
  return { account, password };
}

function readWindowsCredential(service) {
  const script = String.raw`$ErrorActionPreference='Stop'; Add-Type -TypeDefinition @'
using System; using System.Runtime.InteropServices;
public class SeuCredential { [StructLayout(LayoutKind.Sequential, CharSet=CharSet.Unicode)] public struct CREDENTIAL { public UInt32 Flags; public UInt32 Type; public IntPtr TargetName; public IntPtr Comment; public System.Runtime.InteropServices.ComTypes.FILETIME LastWritten; public UInt32 CredentialBlobSize; public IntPtr CredentialBlob; public UInt32 Persist; public UInt32 AttributeCount; public IntPtr Attributes; public IntPtr TargetAlias; public IntPtr UserName; }
[DllImport("Advapi32.dll", EntryPoint="CredReadW", CharSet=CharSet.Unicode, SetLastError=true)] public static extern bool CredRead(string target, UInt32 type, UInt32 flags, out IntPtr credential);
[DllImport("Advapi32.dll")] public static extern void CredFree(IntPtr credential); }
'@; $ptr=[IntPtr]::Zero; if(-not [SeuCredential]::CredRead($env:SEU_CRED_TARGET,1,0,[ref]$ptr)){ $code=[Runtime.InteropServices.Marshal]::GetLastWin32Error(); if($code -eq 1168){exit 1168}; exit 1 }; try { $c=[Runtime.InteropServices.Marshal]::PtrToStructure($ptr,[type][SeuCredential+CREDENTIAL]); $u=[Runtime.InteropServices.Marshal]::PtrToStringUni($c.UserName); $bytes=New-Object byte[] $c.CredentialBlobSize; if($bytes.Length){[Runtime.InteropServices.Marshal]::Copy($c.CredentialBlob,$bytes,0,$bytes.Length)}; $p=[Text.Encoding]::Unicode.GetString($bytes).TrimEnd([char]0); if(-not $p){$p=[Text.Encoding]::UTF8.GetString($bytes).TrimEnd([char]0)}; [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($u+[char]10+$p)) } finally { [SeuCredential]::CredFree($ptr) }`;
  try {
    const encoded = childProcess.execFileSync("powershell.exe", ["-NoProfile", "-NonInteractive", "-Command", script], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"], env: { ...process.env, SEU_CRED_TARGET: service } }).trim();
    const [account, password] = Buffer.from(encoded, "base64").toString("utf8").split("\n");
    if (!account) return { state: "credential_unreadable", reason: "account_missing" };
    if (!password) return { state: "credential_unreadable", reason: "password_empty" };
    secrets.push(password);
    return { account, password };
  } catch (error) {
    if (error?.code === "ENOENT") return { state: "credential_unreadable", reason: "keychain_tool_missing" };
    if (error?.status === 1168) return { state: "credential_missing" };
    return { state: "credential_unreadable", reason: "keychain_unavailable" };
  }
}

function readLinuxCredential(service) {
  try {
    const password = childProcess.execFileSync("secret-tool", ["lookup", "service", service], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] }).replace(/[\r\n]+$/, "");
    let account = "";
    try {
      const attributes = childProcess.execFileSync("secret-tool", ["search", "service", service], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
      account = /(?:username|account):\s*(.+)/i.exec(attributes)?.[1]?.trim() ?? "";
    } catch {}
    if (!account && password.includes("\n")) { const lines = password.split(/\r?\n/); account = lines.shift(); secrets.push(lines.join("\n")); return { account, password: lines.join("\n") }; }
    secrets.push(password);
    if (!account) return { state: "credential_unreadable", reason: "account_missing" };
    if (!password) return { state: "credential_unreadable", reason: "password_empty" };
    return { account, password };
  } catch (error) {
    if (error?.code === "ENOENT") return { state: "credential_unreadable", reason: "keychain_tool_missing" };
    if (error?.status === 1) return { state: "credential_missing" };
    return { state: "credential_unreadable", reason: "keychain_unavailable" };
  }
}

// 登录空间：指定 --space 时必须是本命令自己的空间；新建或复用都只碰自己拥有的空间。
// 匹配与所有权判定都交给 campus.js 的 findSpace + decideSpace，但 emit 出去的状态名、
// reason、hint 仍是本命令自己的：missingState 传 space_unavailable，错名空间额外报 wrong_space。
async function openLoginTask() {
  const spaces = await listTaskSpaces();
  const existing = findSpace(spaces, spaceName, input.space);
  const decision = decideSpace(existing, {
    name: spaceName, space: input.space, resume: input.resume, missingState: "space_unavailable",
  });
  if (decision.action === "missing") {
    return existing
      ? { state: decision.state, reason: "wrong_space", space: decision.space, name: existing.name }
      : { state: decision.state, reason: "space_missing", space: decision.space };
  }
  if (decision.action === "blocked") {
    // 已经交给用户的空间不能再抢：用户在登录中，抢走会打断他。
    return {
      state: decision.state,
      space: decision.space,
      hint: "用户完成登录后，用 --space " + decision.space + " --resume 继续。",
    };
  }
  const task = decision.action === "create" ? await taskSpace(spaceName)
    : decision.action === "takeover" ? await takeOverTaskSpace(decision.space)
    : decision.action === "claim" ? await claimTaskSpace(decision.space)
    : await taskSpace(decision.space);
  announce(task, decision.newSpace);
  return { task };
}

// 交给用户自己登录：不填任何字段，不提交任何表单。
async function interactiveOutcome(task, page) {
  try {
    await page.goto(loginUrl, { timeout: 15000 });
  } catch {
    // 跳转可能在中转页就返回，下面按最终落点判断。
  }
  const atLoginPage = await atLogin(page);
  const usable = await page.evaluate(loggedIn).catch(() => false);
  const where = await page.evaluate(pageWhere).catch(() => null);
  if (!atLoginPage && usable) return { state: "ok", space: task.spaceId, where };
  // 停在登录页，或者落点无法确认已登录：都把空间交回用户，不替他把表单填了。
  await handBack(task);
  return {
    state: "login_pending",
    space: task.spaceId,
    reason: stoppedAtGateway ? "vpn_gateway" : atLoginPage ? "login_page" : "session_unverified",
    url: where?.url ?? loginUrl,
    hint: stoppedAtGateway ? gatewayHint
      : "请在 Ego Lite 里完成登录；之后用 --space " + task.spaceId + " --resume 继续。",
  };
}

// 钥匙串自动登录：只提交一次，口令错误不重试，出现验证码就停下把空间交回用户。
async function autoOutcome(task, page) {
  if (await page.evaluate(loggedIn).catch(() => false)) {
    // 已经有会话就不碰钥匙串：少一次系统授权，也不会多一次提交。
    return { state: "ok", space: task.spaceId, reused: true, where: await page.evaluate(pageWhere).catch(() => null) };
  }
  try {
    await page.goto(loginUrl, { timeout: 15000 });
  } catch {
    // 同上：按最终落点判断。
  }
  const formReady = await page.waitForSelector(accountSelector, { timeout: 12000 }).then(() => true, () => false);
  if (!formReady) {
    if (await page.evaluate(loggedIn).catch(() => false)) {
      return { state: "ok", space: task.spaceId, where: await page.evaluate(pageWhere).catch(() => null) };
    }
    await handBack(task);
    return { state: "login_failed", reason: "form_unavailable", space: task.spaceId };
  }
  // 验证码先看：出现验证码就完全不读凭据、不填表、不提交。
  if (await page.evaluate(captchaVisible, captchaSelector).catch(() => false)) {
    await handBack(task);
    return {
      state: "captcha_required",
      space: task.spaceId,
      hint: "统一认证要求验证码，自动登录已停下；请在 Ego Lite 里手动完成这次登录。",
    };
  }
  const credential = readKeychain(String(input.service ?? ""));
  if (credential.state) {
    await handBack(task);
    return {
      state: credential.state,
      reason: credential.reason,
      space: task.spaceId,
      hint: credential.state === "credential_missing"
        ? "钥匙串里没有这个条目：security add-generic-password -U -s " + input.service + " -a '一卡通号' -w"
        : "钥匙串条目读不出来，请在本机终端重新写入凭据。",
    };
  }
  secrets.push(credential.password);
  await page.fill(accountSelector, credential.account);
  await page.fill(passwordSelector, credential.password);
  // 只提交一次：口令错误绝不重试，避免触发风控。
  try {
    await page.click(submitSelector, { timeout: 8000 });
  } catch {
    await page.evaluate(clickSubmit).catch(() => false);
  }
  await page.waitForFunction(loggedIn, true, { timeout: 25000 }).catch(() => {});
  const ok = await page.evaluate(loggedIn).catch(() => false);
  const feedback = await page.evaluate(pageText).catch(() => "");
  if (ok) {
    return { state: "ok", space: task.spaceId, where: await page.evaluate(pageWhere).catch(() => null) };
  }
  // 失败前把口令从页面上抹掉，再把空间交回用户。
  await page.fill(passwordSelector, "").catch(() => {});
  await handBack(task);
  if (/用户名或密码错误|账号或密码错误|密码错误/.test(feedback)) {
    return {
      state: "bad_credentials",
      space: task.spaceId,
      hint: "统一认证返回口令错误；为避免触发风控不再重试。更新凭据：security add-generic-password -U -s "
        + input.service + " -a '一卡通号' -w",
    };
  }
  return { state: "login_failed", space: task.spaceId };
}

async function loginOutcome(action) {
  const opened = await openLoginTask();
  if (opened.state) return opened;
  const task = opened.task;
  try {
    const page = await openPage(task);
    if (!page) {
      await handBack(task);
      return { state: "no_page", space: task.spaceId, reason: "no_usable_tab" };
    }
    return action === "auto" ? await autoOutcome(task, page) : await interactiveOutcome(task, page);
  } catch (error) {
    await handBack(task);
    return { state: "login_error", space: task.spaceId, message: scrub(error) };
  }
}

// 只读检查：不新建空间、不接管空间、不提交表单，只在已有的本命令空间里读一次会话。
async function sessionOutcome() {
  const spaces = await listTaskSpaces();
  let target;
  if (input.space) {
    target = findSpace(spaces, spaceName, input.space);
    if (!target) return { state: "space_unavailable", reason: "space_missing", space: input.space };
  } else {
    const ours = spaces.filter(space => String(space.name ?? "").startsWith(campusSpacePrefix));
    const usable = ours.filter(isOurs);
    if (usable.length) {
      target = usable[0];
    } else {
      // 没有自己拥有的空间时如实说明：要么已交给用户，要么归用户所有，要么根本没有。
      const waiting = ours.find(isHandedOff);
      if (waiting) {
        return { state: "login_pending", space: waiting.id, reason: "space_delegated", hint: "空间已交给用户，只读检查不接管它。" };
      }
      const owned = ours.find(isUserOwned);
      if (owned) {
        return { state: "space_user_owned", space: owned.id, hint: "空间归用户所有，只读检查不接管它。" };
      }
      return { state: "no_space", hint: "没有可复用的任务空间，先运行 seu-cli login。" };
    }
  }
  if (isHandedOff(target)) {
    return { state: "login_pending", space: target.id, reason: "space_delegated", hint: "空间已交给用户，只读检查不接管它。" };
  }
  if (isUserOwned(target)) {
    return { state: "space_user_owned", space: target.id, hint: "空间归用户所有，只读检查不接管它。" };
  }
  try {
    const task = await taskSpace(target.id);
    announce(task, false);
    const page = await openPage(task);
    if (!page) return { state: "no_page", space: task.spaceId, reason: "no_usable_tab" };
    try {
      await page.goto(probeUrl, { timeout: 14000 });
    } catch {
      // 跳转可能在中转页就返回，下面按最终落点判断。
    }
    const atLoginPage = await atLogin(page);
    const usable = await page.evaluate(loggedIn).catch(() => false);
    const where = await page.evaluate(pageWhere).catch(() => null);
    return {
      state: atLoginPage || !usable ? "login_required" : "ok",
      space: task.spaceId,
      name: target.name,
      where,
    };
  } catch (error) {
    return { state: "session_error", space: target.id, message: scrub(error) };
  }
}

// 收掉任务空间：指定 --space 时只收那一个；不带 --space 时只收本命令自己拥有的空间。
// 指定的空间也必须是 seu-cli 自己的校园空间：不是就拒绝，不去碰别人的空间。
async function logoutOutcome() {
  const spaces = await listTaskSpaces();
  let targets;
  if (input.space) {
    const target = findSpace(spaces, spaceName, input.space);
    if (!target) return { state: "space_unavailable", reason: "space_missing", space: input.space };
    if (!String(target.name ?? "").startsWith(campusSpacePrefix)) {
      return { state: "space_unavailable", reason: "foreign_space", space: target.id, name: target.name };
    }
    targets = [target];
  } else {
    targets = spaces.filter(space => isOurs(space) && String(space.name ?? "").startsWith(campusSpacePrefix));
  }
  if (!targets.length) return { state: "no_space", finished: [] };
  const finished = [];
  const failed = [];
  const refused = [];
  for (const space of targets) {
    if (isUserOwned(space) && !input.force) {
      refused.push(space.id);
      continue;
    }
    try {
      const task = isHandedOff(space) ? await takeOverTaskSpace(space.id)
        : isUserOwned(space) ? await claimTaskSpace(space.id)
        : await taskSpace(space.id);
      const receipt = await task.finish({ keep: [] });
      if (receipt?.closedSpace === false) {
        failed.push({ space: space.id, message: "任务空间含受保护的标签页，未关闭。" });
        continue;
      }
      finished.push(space.id);
    } catch (error) {
      failed.push({ space: space.id, message: scrub(error) });
    }
  }
  if (failed.length) return { state: "logout_error", finished, failed, refused };
  if (!finished.length) return { state: "space_user_owned", finished, refused, hint: "空间归用户所有，加 --force 才会收掉。" };
  return { state: "ok", finished, refused };
}

async function main() {
  const action = input.action || "login";
  if (action === "logout") return emit(await logoutOutcome());
  if (action === "session") return emit(await sessionOutcome());
  return emit(await loginOutcome(action));
}

const failureStates = { login: "login_error", auto: "login_error", session: "session_error", logout: "logout_error" };
try {
  await main();
} catch (error) {
  emit({ state: failureStates[input.action] ?? "login_error", message: scrub(error) });
}

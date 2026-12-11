// Node-hosted Chrome/Edge CDP runner for seu-cli.
// Runs business scripts in the Node host context (so page navigations never destroy
// script execution) and drives Chrome over WebSocket CDP with persistent profile reuse.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawn } from 'node:child_process';

async function getVersion(port) {
  if (!port) return null;
  try {
    const r = await fetch(`http://127.0.0.1:${port}/json/version`);
    return r.ok ? await r.json() : null;
  } catch {
    return null;
  }
}

async function closeBrowserOverCdp(wsUrl) {
  if (!wsUrl || typeof WebSocket === 'undefined') return;
  await new Promise(resolve => {
    let done = false;
    const finish = () => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      try { ws?.close(); } catch {}
      resolve();
    };
    const timer = setTimeout(finish, 3000);
    timer.unref?.();
    let ws = null;
    try {
      ws = new WebSocket(wsUrl);
    } catch {
      finish();
      return;
    }
    ws.onopen = () => {
      try {
        ws.send(JSON.stringify({ id: 1, method: 'Browser.close' }));
      } catch {
        finish();
      }
    };
    ws.onmessage = e => {
      try {
        const m = JSON.parse(e.data);
        if (m.id === 1) finish();
      } catch {}
    };
    ws.onerror = finish;
    ws.onclose = finish;
  });
}

async function runIdleReaper() {
  const profileArg = process.argv.find(a => a.startsWith('--profile='))?.slice('--profile='.length);
  const reaperProfile = (profileArg || process.env.SEU_CLI_REAPER_PROFILE || '').trim()
    || path.join(os.homedir(), '.seu-cli', 'chrome-profile');
  fs.mkdirSync(reaperProfile, { recursive: true, mode: 0o700 });
  const reaperPidFile = path.join(reaperProfile, 'reaper.pid');
  const lastUsedFile = path.join(reaperProfile, 'last-used.txt');
  const portRecordFile = path.join(reaperProfile, 'devtools-port.json');
  const pollMs = Number(process.env.SEU_CLI_IDLE_POLL_MS) > 0 ? Number(process.env.SEU_CLI_IDLE_POLL_MS) : 60_000;
  const idleMs = Number(process.env.SEU_CLI_IDLE_TIMEOUT_MS) > 0 ? Number(process.env.SEU_CLI_IDLE_TIMEOUT_MS) : 15 * 60 * 1000;

  const cleanupReaperPid = () => {
    try {
      const recorded = Number(fs.readFileSync(reaperPidFile, 'utf8').trim());
      if (!recorded || recorded === process.pid) {
        fs.unlinkSync(reaperPidFile);
      }
    } catch {}
  };

  try {
    fs.writeFileSync(reaperPidFile, String(process.pid), { mode: 0o600 });
  } catch {
    process.exit(0);
  }

  for (;;) {
    await new Promise(r => setTimeout(r, pollMs));
    try {
      const recorded = Number(fs.readFileSync(reaperPidFile, 'utf8').trim());
      if (recorded && recorded !== process.pid) {
        try {
          process.kill(recorded, 0);
          process.exit(0);
        } catch {}
      }
    } catch {}

    let savedPort = null;
    try {
      savedPort = JSON.parse(fs.readFileSync(portRecordFile, 'utf8')).port;
    } catch {}

    const ver = await getVersion(savedPort);
    if (ver === null) {
      cleanupReaperPid();
      process.exit(0);
    }

    let lastUsed = 0;
    try {
      lastUsed = Number(fs.readFileSync(lastUsedFile, 'utf8').trim());
    } catch {}
    if (!Number.isFinite(lastUsed) || lastUsed <= 0) {
      try {
        fs.writeFileSync(lastUsedFile, String(Date.now()), { mode: 0o600 });
      } catch {}
      continue;
    }

    if (Date.now() - lastUsed >= idleMs) {
      await closeBrowserOverCdp(ver.webSocketDebuggerUrl);
      await new Promise(r => setTimeout(r, 500));
      try { fs.unlinkSync(portRecordFile); } catch {}
      cleanupReaperPid();
      process.exit(0);
    }
  }
}

if (process.argv.includes('--idle-reaper')) {
  await runIdleReaper();
  process.exit(0);
}

const rawInput = fs.readFileSync(0, 'utf8');
const payload = JSON.parse(rawInput);

if (typeof WebSocket === 'undefined') {
  console.log('SEU_CLI_RESULT ' + JSON.stringify({ state: 'browser_error', reason: 'node_websocket_unsupported' }));
  process.exit(0);
}

function findChrome() {
  const candidates = process.platform === 'win32'
    ? [
        path.join(process.env.PROGRAMFILES || '', 'Google/Chrome/Application/chrome.exe'),
        path.join(process.env['PROGRAMFILES(X86)'] || '', 'Microsoft/Edge/Application/msedge.exe'),
        path.join(process.env.LOCALAPPDATA || '', 'Google/Chrome/Application/chrome.exe'),
        path.join(process.env['PROGRAMFILES(X86)'] || '', 'Google/Chrome/Application/chrome.exe'),
      ]
    : process.platform === 'darwin'
      ? ['/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', '/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge']
      : ['google-chrome', 'chromium', 'chromium-browser', 'microsoft-edge'];
  for (const p of candidates) {
    if (p && fs.existsSync(p)) return p;
  }
  return candidates[0];
}

function isPidAlive(pid) {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    return err?.code === 'EPERM';
  }
}

const profile = payload.profile || path.join(os.homedir(), '.seu-cli', 'chrome-profile');
fs.mkdirSync(profile, { recursive: true, mode: 0o700 });
const record = path.join(profile, 'devtools-port.json');
const lastUsedFile = path.join(profile, 'last-used.txt');
const reaperPidFile = path.join(profile, 'reaper.pid');
const touchLastUsed = () => {
  try {
    fs.writeFileSync(lastUsedFile, String(Date.now()), { mode: 0o600 });
  } catch {}
};
touchLastUsed();

const action = payload.input?.action;

function ensureIdleReaper() {
  if (action === 'login') return;
  try {
    const existingPid = Number(fs.readFileSync(reaperPidFile, 'utf8').trim());
    if (isPidAlive(existingPid)) return;
  } catch {}
  const reaperSource = [
    "import fs from 'node:fs';",
    "import os from 'node:os';",
    "import path from 'node:path';",
    getVersion.toString(),
    closeBrowserOverCdp.toString(),
    runIdleReaper.toString(),
    'await runIdleReaper();',
  ].join('\n');
  try {
    const reaper = spawn(
      process.execPath,
      ['--input-type=module', '-e', reaperSource, '--', '--idle-reaper', `--profile=${profile}`],
      {
        detached: true,
        stdio: 'ignore',
        env: { ...process.env, SEU_CLI_REAPER_PROFILE: profile },
      },
    );
    reaper.unref();
  } catch {}
}

let port = null;
let version = null;
try {
  const saved = JSON.parse(fs.readFileSync(record, 'utf8'));
  port = saved.port;
  version = await getVersion(port);
} catch {}

if (!version) {
  const chrome = payload.chrome || findChrome();
  const child = spawn(
    chrome,
    ['--remote-debugging-port=0', `--user-data-dir=${profile}`, '--no-first-run', '--no-default-browser-check', 'about:blank'],
    { stdio: 'ignore', detached: true },
  );
  child.unref();
  const active = path.join(profile, 'DevToolsActivePort');
  const deadline = Date.now() + 12000;
  while (Date.now() < deadline) {
    try {
      port = Number(fs.readFileSync(active, 'utf8').split(/\r?\n/)[0]);
      version = await getVersion(port);
      if (version) break;
    } catch {}
    await new Promise(r => setTimeout(r, 100));
  }
  if (!version) {
    console.log('SEU_CLI_RESULT ' + JSON.stringify({ state: 'browser_error', reason: 'chrome_start_failed' }));
    process.exit(0);
  }
  fs.writeFileSync(record, JSON.stringify({ port }), { mode: 0o600 });
}

ensureIdleReaper();

async function listPageTargets() {
  const list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  return Array.isArray(list) ? list.filter(t => t.type === 'page') : [];
}

const targets = await listPageTargets();
let target = targets[0];
if (!target) {
  target = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: 'PUT' })).json();
}

const pagesMap = new Map();
const targetPages = new Map();
const openedPages = [];
const extraTargetIds = new Set();
let popupSeq = 0;
let extraTabSeq = 0;
let handedOffToUser = false;

function resolveInPageFn(spec, mode, value) {
  const docs = [document];
  for (const f of document.querySelectorAll('iframe')) {
    try {
      if (f.contentDocument) docs.push(f.contentDocument);
    } catch {}
  }

  const isVisible = el => !!(el && (el.getClientRects().length || el.offsetWidth || el.offsetHeight));

  const queryText = text => {
    const out = [];
    for (const doc of docs) {
      const all = doc.querySelectorAll('button, a, [role="button"], [role="tab"], li, span, div, label, uni-button, uni-view');
      for (const el of all) {
        if (!isVisible(el)) continue;
        if ((el.textContent || '').trim() === text) out.push(el);
      }
    }
    if (out.length <= 1) return out;
    // Prefer innermost elements that don't contain another matched descendant.
    return out.filter(el => !out.some(other => other !== el && el.contains(other)));
  };

  let matches = [];
  if (spec.startsWith('text=')) {
    let want = spec.slice(5);
    if ((want.startsWith('"') && want.endsWith('"')) || (want.startsWith("'") && want.endsWith("'"))) {
      try { want = JSON.parse(want); } catch { want = want.slice(1, -1); }
    }
    matches = queryText(want);
  } else if (spec.startsWith('loc=role:')) {
    const m = /^loc=role:([a-zA-Z0-9_-]+)\[name=(?:"([^"]*)"|'([^']*)')\]$/.exec(spec);
    if (m) {
      const role = m[1].toLowerCase();
      const name = m[2] ?? m[3] ?? '';
      const sel = role === 'button'
        ? 'button, [role="button"], input[type="button"], input[type="submit"]'
        : role === 'link'
          ? 'a, [role="link"]'
          : `[role="${role}"]`;
      for (const doc of docs) {
        for (const el of doc.querySelectorAll(sel)) {
          if (!isVisible(el)) continue;
          const label = (el.getAttribute('aria-label') || el.textContent || '').trim();
          if (label === name) matches.push(el);
        }
      }
    }
  } else {
    let css = spec.startsWith('css=') ? spec.slice(4) : spec;
    let nth = null;
    const nthMatch = /^(.*?)\s*>>\s*nth=(\d+)\s*$/.exec(css);
    if (nthMatch) {
      css = nthMatch[1].trim();
      nth = Number(nthMatch[2]);
    }
    let textFilter = null;
    const textIsMatch = /^(.*):text-is\((?:"([^"]*)"|'([^']*)')\)\s*$/.exec(css);
    if (textIsMatch) {
      css = textIsMatch[1].trim() || '*';
      textFilter = textIsMatch[2] ?? textIsMatch[3] ?? '';
    }
    for (const doc of docs) {
      try {
        for (const el of doc.querySelectorAll(css)) {
          if (textFilter !== null && (el.textContent || '').trim() !== textFilter) continue;
          matches.push(el);
        }
      } catch {}
    }
    if (nth !== null) {
      matches = matches[nth] ? [matches[nth]] : [];
    }
  }

  const el = matches[0] || null;
  if (!el) return false;
  if (mode === 'exists') return isVisible(el);
  if (mode === 'click') {
    el.scrollIntoView?.({ block: 'center', inline: 'center' });
    el.click();
    return true;
  }
  if (mode === 'fill') {
    el.focus();
    el.value = value;
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
    return true;
  }
  return false;
}

async function createPage(wsUrl, initialUrl, targetId) {
  const ws = new WebSocket(wsUrl);
  await new Promise((res, rej) => {
    ws.onopen = res;
    ws.onerror = rej;
  });

  let seq = 0;
  let cachedUrl = initialUrl || 'about:blank';
  let knownIdsPromise = null;
  const pending = new Map();
  const eventWaiters = new Map();
  const activeTimers = new Set();

  ws.onmessage = e => {
    const m = JSON.parse(e.data);
    if (m.id && pending.has(m.id)) {
      const p = pending.get(m.id);
      pending.delete(m.id);
      m.error ? p.reject(new Error(m.error.message || 'cdp_error')) : p.resolve(m.result);
      return;
    }
    if (m.method === 'Page.frameNavigated' && !m.params?.frame?.parentId && m.params?.frame?.url) {
      cachedUrl = m.params.frame.url;
    } else if (m.method === 'Page.navigatedWithinDocument' && m.params?.url) {
      cachedUrl = m.params.url;
    }
    if (m.method && eventWaiters.has(m.method)) {
      const list = eventWaiters.get(m.method);
      eventWaiters.delete(m.method);
      for (const resolve of list) resolve(m.params || {});
    }
  };

  function send(method, params = {}) {
    const id = ++seq;
    ws.send(JSON.stringify({ id, method, params }));
    return new Promise((resolve, reject) => pending.set(id, { resolve, reject }));
  }

  function waitForCdpEvent(method, timeoutMs = 15000) {
    return new Promise(resolve => {
      const list = eventWaiters.get(method) || [];
      const timer = setTimeout(() => {
        activeTimers.delete(timer);
        resolve(null);
      }, timeoutMs);
      timer.unref?.();
      activeTimers.add(timer);
      const wrapped = params => {
        clearTimeout(timer);
        activeTimers.delete(timer);
        resolve(params);
      };
      list.push(wrapped);
      eventWaiters.set(method, list);
    });
  }

  await Promise.all([send('Page.enable'), send('Runtime.enable'), send('Network.enable')]);

  if (action !== 'login' && action !== 'auto') {
    await send('Network.setBlockedURLs', {
      urls: ['*.png', '*.jpg', '*.jpeg', '*.gif', '*.webp', '*.woff', '*.woff2', '*.ttf', '*.mp4'],
    }).catch(() => {});
  }

  async function evalInPage(fn, arg) {
    const expression = typeof fn === 'function'
      ? `(${fn.toString()})(${arg === undefined ? '' : JSON.stringify(arg)})`
      : `(${String(fn)})(${arg === undefined ? '' : JSON.stringify(arg)})`;
    const res = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    if (res?.exceptionDetails) {
      throw new Error(res.exceptionDetails.text || 'evaluate_failed');
    }
    return res?.result?.value;
  }

  async function adoptNewTarget(baselineIds) {
    const current = await listPageTargets();
    const added = current.find(t => !baselineIds.has(t.id) && t.webSocketDebuggerUrl);
    if (!added) return null;
    if (targetPages.has(added.id)) return targetPages.get(added.id);
    if (added.id && added.id !== target.id) {
      extraTargetIds.add(added.id);
    }
    const label = `popup-${++popupSeq}`;
    const popupPage = await createPage(added.webSocketDebuggerUrl, added.url, added.id);
    popupPage.__label = label;
    pagesMap.set(label, popupPage);
    targetPages.set(added.id, popupPage);
    return popupPage;
  }

  const pageObj = {
    __targetId: targetId,
    goto: async (url, opts = {}) => {
      const prevUrl = cachedUrl;
      const loaded = waitForCdpEvent('Page.loadEventFired', opts.timeout || 15000);
      await send('Page.navigate', { url });
      await loaded;
      cachedUrl = await evalInPage(() => location.href).catch(() => (cachedUrl !== prevUrl ? cachedUrl : url));
    },
    url: () => cachedUrl,
    evaluate: async (fn, arg) => {
      const val = await evalInPage(fn, arg);
      return val;
    },
    waitForFunction: async (fn, arg, opts = {}) => {
      const end = Date.now() + (opts.timeout || 30000);
      while (Date.now() < end) {
        try {
          if (await pageObj.evaluate(fn, arg)) return;
        } catch {}
        await new Promise(r => setTimeout(r, 100));
      }
      throw new Error('waitForFunction timeout');
    },
    waitForSelector: async (sel, opts = {}) => {
      const end = Date.now() + (opts.timeout || 15000);
      while (Date.now() < end) {
        try {
          const ok = await evalInPage(([fnSrc, s]) => {
            const fn = new Function('return ' + fnSrc)();
            return fn(s, 'exists', null);
          }, [resolveInPageFn.toString(), sel]);
          if (ok) return true;
        } catch {}
        await new Promise(r => setTimeout(r, 100));
      }
      throw new Error('waitForSelector timeout');
    },
    waitForEvent: async (name, opts = {}) => {
      if (name !== 'popup') return null;
      const baseline = knownIdsPromise
        ? await knownIdsPromise
        : new Set((await listPageTargets()).map(t => t.id));
      const end = Date.now() + (opts.timeout || 10000);
      while (Date.now() < end) {
        const adopted = await adoptNewTarget(baseline).catch(() => null);
        if (adopted) return adopted;
        await new Promise(r => setTimeout(r, 150));
      }
      return null;
    },
    waitForTimeout: ms => new Promise(r => setTimeout(r, ms)),
    click: async sel => {
      const baseline = new Set((await listPageTargets()).map(t => t.id));
      knownIdsPromise = Promise.resolve(baseline);
      const clicked = await evalInPage(([fnSrc, s]) => {
        const fn = new Function('return ' + fnSrc)();
        return fn(s, 'click', null);
      }, [resolveInPageFn.toString(), sel]);
      await new Promise(r => setTimeout(r, 250));
      if (clicked) {
        cachedUrl = await evalInPage(() => location.href).catch(() => cachedUrl);
      }
      const adopted = await adoptNewTarget(baseline).catch(() => null);
      return {
        clicked: Boolean(clicked),
        popups: adopted ? [{ label: adopted.__label, url: adopted.url() }] : [],
      };
    },
    fill: async (sel, val) => evalInPage(([fnSrc, s, v]) => {
      const fn = new Function('return ' + fnSrc)();
      return fn(s, 'fill', v);
    }, [resolveInPageFn.toString(), sel, val]),
    content: async () => evalInPage(() => document.documentElement?.outerHTML || ''),
    frames: () => [],
    close: () => {
      for (const timer of activeTimers) clearTimeout(timer);
      activeTimers.clear();
      try { ws.close(); } catch {}
    },
  };
  openedPages.push(pageObj);
  if (targetId) targetPages.set(targetId, pageObj);
  return pageObj;
}

const page = await createPage(target.webSocketDebuggerUrl, target.url, target.id);
pagesMap.set('main', page);

const task = {
  id: 1,
  spaceId: 1,
  name: payload.input?.name || 'seu-cli',
  ownership: 'agent',
  page: label => (label && pagesMap.has(label) ? pagesMap.get(label) : page),
  pages: async () => [...openedPages],
  newPage: async () => {
    const created = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: 'PUT' })).json();
    if (created?.id && created.id !== target.id) {
      extraTargetIds.add(created.id);
    }
    const label = `tab-${++extraTabSeq}`;
    const newPageObj = await createPage(created.webSocketDebuggerUrl, created.url || 'about:blank', created.id);
    newPageObj.__label = label;
    pagesMap.set(label, newPageObj);
    return newPageObj;
  },
  tabs: async () => [{ label: 'main', url: page.url(), page }],
  adopt: async () => page,
  handOff: async () => { handedOffToUser = true; },
  handOver:async()=>{ handedOffToUser = true; },
  finish:async()=>{},
};

globalThis.input = { ...(payload.input || {}), auto_finish: true };
globalThis.privateCredential = payload.privateCredential || {};
globalThis.taskSpace = async () => {
  console.log('SEU_CLI_PROGRESS ' + JSON.stringify({ space: task.spaceId, new_space: false }));
  return task;
};
globalThis.listSpaces = async () => [{ id: task.spaceId, name: task.name, ownership: task.ownership }];
globalThis.listTaskSpaces = globalThis.listSpaces;
globalThis.takeOverTaskSpace = async () => task;
globalThis.claimTaskSpace = async () => task;

const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
try {
  const fn = new AsyncFunction('input', 'privateCredential', payload.script);
  await fn(globalThis.input, globalThis.privateCredential);
  if (globalThis.__seuAutoFinishPromise) {
    await globalThis.__seuAutoFinishPromise.catch(() => {});
  }
} catch (err) {
  console.log('SEU_CLI_RESULT ' + JSON.stringify({ state: 'browser_error', reason: String(err?.message || err) }));
} finally {
  touchLastUsed();
  for (const p of openedPages) p.close();
  if (globalThis.input?.auto_finish && action !== 'login' && !handedOffToUser && extraTargetIds.size > 0) {
    await Promise.all(
      [...extraTargetIds].map(id => fetch(`http://127.0.0.1:${port}/json/close/${id}`).catch(() => {})),
    );
  }
}

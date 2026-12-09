// Node-hosted Chrome/Edge CDP runner for seu-cli.
// Runs business scripts in the Node host context (so page navigations never destroy
// script execution) and drives Chrome over WebSocket CDP with persistent profile reuse.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawn } from 'node:child_process';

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

const profile = payload.profile || path.join(os.homedir(), '.seu-cli', 'chrome-profile');
fs.mkdirSync(profile, { recursive: true, mode: 0o700 });
const record = path.join(profile, 'devtools-port.json');

async function getVersion(port) {
  if (!port) return null;
  try {
    const r = await fetch(`http://127.0.0.1:${port}/json/version`);
    return r.ok ? await r.json() : null;
  } catch {
    return null;
  }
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

const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
let target = targets.find(t => t.type === 'page') || targets[0];
if (!target) {
  target = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: 'PUT' })).json();
}

const ws = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((res, rej) => {
  ws.onopen = res;
  ws.onerror = rej;
});

let seq = 0;
const pending = new Map();
const eventWaiters = new Map();

ws.onmessage = e => {
  const m = JSON.parse(e.data);
  if (m.id && pending.has(m.id)) {
    const p = pending.get(m.id);
    pending.delete(m.id);
    m.error ? p.reject(new Error(m.error.message || 'cdp_error')) : p.resolve(m.result);
    return;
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

function waitForEvent(method, timeoutMs = 15000) {
  return new Promise(resolve => {
    const list = eventWaiters.get(method) || [];
    const timer = setTimeout(() => resolve(null), timeoutMs);
    const wrapped = params => {
      clearTimeout(timer);
      resolve(params);
    };
    list.push(wrapped);
    eventWaiters.set(method, list);
  });
}

await send('Page.enable');
await send('Runtime.enable');
await send('Network.enable');

// Block heavy static assets on non-login scrapes (keep images on login/auto for CAPTCHA).
const action = payload.input?.action;
if (action !== 'login' && action !== 'auto') {
  await send('Network.setBlockedURLs', {
    urls: ['*.png', '*.jpg', '*.jpeg', '*.gif', '*.webp', '*.woff', '*.woff2', '*.ttf', '*.mp4'],
  }).catch(() => {});
}

let cachedUrl = target.url || 'about:blank';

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

const page = {
  goto: async (url, opts = {}) => {
    const loaded = waitForEvent('Page.loadEventFired', opts.timeout || 15000);
    await send('Page.navigate', { url });
    await loaded;
    cachedUrl = await evalInPage(() => location.href).catch(() => url);
  },
  url: () => cachedUrl,
  evaluate: async (fn, arg) => {
    const val = await evalInPage(fn, arg);
    cachedUrl = await evalInPage(() => location.href).catch(() => cachedUrl);
    return val;
  },
  waitForFunction: async (fn, arg, opts = {}) => {
    const end = Date.now() + (opts.timeout || 30000);
    while (Date.now() < end) {
      try {
        if (await page.evaluate(fn, arg)) return;
      } catch {}
      await new Promise(r => setTimeout(r, 100));
    }
    throw new Error('waitForFunction timeout');
  },
  waitForTimeout: ms => new Promise(r => setTimeout(r, ms)),
  click: async sel => evalInPage(s => { const el = document.querySelector(s); if (el) el.click(); return !!el; }, sel),
  fill: async (sel, val) => evalInPage(([s, v]) => {
    const el = document.querySelector(s);
    if (!el) return false;
    el.focus();
    el.value = v;
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
    return true;
  }, [sel, val]),
  content: async () => evalInPage(() => document.documentElement?.outerHTML || ''),
  frames: () => [],
};

const task = {
  id: 1,
  spaceId: 1,
  name: payload.input?.name || 'seu-cli',
  ownership: 'agent',
  page: () => page,
  pages: async () => [page],
  newPage: async () => page,
  tabs: async () => [{ label: 'main', url: cachedUrl, page }],
  adopt: async () => page,
  handOff: async () => {},
  handOver:async()=>{},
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
  ws.close();
}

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

async function listPageTargets() {
  const list = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  return Array.isArray(list) ? list.filter(t => t.type === 'page') : [];
}

const targets = await listPageTargets();
let target = targets[0];
if (!target) {
  target = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: 'PUT' })).json();
}

const action = payload.input?.action;
const pagesMap = new Map();
const targetPages = new Map();
const openedPages = [];
let popupSeq = 0;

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

  function waitForCdpEvent(method, timeoutMs = 15000) {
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

  if (action !== 'login' && action !== 'auto') {
    await send('Network.setBlockedURLs', {
      urls: ['*.png', '*.jpg', '*.jpeg', '*.gif', '*.webp', '*.woff', '*.woff2', '*.ttf', '*.mp4'],
    }).catch(() => {});
  }

  let cachedUrl = initialUrl || 'about:blank';
  let knownIdsPromise = null;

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
      const loaded = waitForCdpEvent('Page.loadEventFired', opts.timeout || 15000);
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
    close: () => { try { ws.close(); } catch {} },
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
  newPage: async () => page,
  tabs: async () => [{ label: 'main', url: page.url(), page }],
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
  for (const p of openedPages) p.close();
}

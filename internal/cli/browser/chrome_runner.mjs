import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawn } from 'node:child_process';
import readline from 'node:readline';

const input = JSON.parse(fs.readFileSync(0, 'utf8'));
if (typeof WebSocket === 'undefined') {
  console.log('SEU_CLI_RESULT ' + JSON.stringify({state:'browser_error',reason:'node_websocket_unsupported'}));
  process.exit(0);
}
function findChrome() {
  const candidates = process.platform === 'win32'
    ? [path.join(process.env.PROGRAMFILES||'', 'Google/Chrome/Application/chrome.exe'),path.join(process.env['PROGRAMFILES(X86)']||'', 'Microsoft/Edge/Application/msedge.exe'),path.join(process.env.LOCALAPPDATA||'', 'Google/Chrome/Application/chrome.exe'),path.join(process.env['PROGRAMFILES(X86)']||'', 'Google/Chrome/Application/chrome.exe')]
    : process.platform === 'darwin' ? ['/Applications/Google Chrome.app/Contents/MacOS/Google Chrome','/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge'] : ['google-chrome','chromium','chromium-browser','microsoft-edge'];
  for (const p of candidates) if (fs.existsSync(p)) return p;
  return candidates[0];
}
const profile=input.profile || path.join(os.homedir(),'.seu-cli','chrome-profile');
fs.mkdirSync(profile,{recursive:true});
const record=path.join(profile,'devtools-port.json');
async function getVersion(port) { try { const r=await fetch(`http://127.0.0.1:${port}/json/version`); return r.ok?await r.json():null; } catch { return null; } }
let port=null, version=null;
try { const saved=JSON.parse(fs.readFileSync(record,'utf8')); port=saved.port; version=await getVersion(port); } catch {}
let child=null;
if (!version) {
  const chrome=input.chrome || findChrome();
  child=spawn(chrome,['--remote-debugging-port=0',`--user-data-dir=${profile}`,'--no-first-run','--no-default-browser-check','about:blank'],{stdio:'ignore',detached:false});
  const active=path.join(profile,'DevToolsActivePort');
  const deadline=Date.now()+12000;
  while(Date.now()<deadline) { try { port=Number(fs.readFileSync(active,'utf8').split(/\r?\n/)[0]); version=await getVersion(port); if(version) break; } catch {} await new Promise(r=>setTimeout(r,100)); }
  if(!version){ console.log('SEU_CLI_RESULT '+JSON.stringify({state:'browser_error',reason:'chrome_start_failed'})); process.exit(0); }
  fs.writeFileSync(record,JSON.stringify({port}),{mode:0o600});
}
const targets=await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
let target=targets.find(t=>t.type==='page')||targets[0];
if(!target){ target=await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`,{method:'PUT'})).json(); }
const ws=new WebSocket(target.webSocketDebuggerUrl); await new Promise((res,rej)=>{ws.onopen=res;ws.onerror=rej;});
let seq=0; const pending=new Map();
ws.onmessage=e=>{ const m=JSON.parse(e.data); if(m.id&&pending.has(m.id)){ const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result); } };
function send(method,params={}){const id=++seq;ws.send(JSON.stringify({id,method,params}));return new Promise((resolve,reject)=>pending.set(id,{resolve,reject}));}
await send('Page.enable'); await send('Runtime.enable');
const runner=`(async()=>{const input=${JSON.stringify(input.input)}; let closed=false; const page={goto:async(url)=>{location.href=url;await new Promise(r=>setTimeout(r,500));},url:()=>location.href,evaluate:async(fn,arg)=>{const f=typeof fn==='string'?new Function('arg','return ('+fn+')(arg)'):fn;return f(arg)},waitForFunction:async(fn,arg,opts={})=>{const end=Date.now()+(opts.timeout||30000);while(Date.now()<end){if(await page.evaluate(fn,arg))return;await new Promise(r=>setTimeout(r,100));}throw Error('waitForFunction timeout')},waitForTimeout:ms=>new Promise(r=>setTimeout(r,ms)),click:async(s)=>document.querySelector(s)?.click(),fill:async(s,v)=>{const e=document.querySelector(s);if(e){e.value=v;e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));}},content:()=>document.documentElement.outerHTML,frames:()=>[...document.querySelectorAll('iframe')].map(f=>({url:()=>f.src,evaluate:async(fn,arg)=>{try{return fn.call(f.contentWindow,arg)}catch{return null}}}))};const task={id:'local',name:'seu-cli',page,pages:async()=>[page],newPage:async()=>page,finish:async()=>{closed=true},handOver:async()=>{}};globalThis.taskSpace=async()=>{console.log("SEU_CLI_PROGRESS "+JSON.stringify({space:task.id,new_space:false}));return task;};globalThis.listSpaces=async()=>[{id:task.id,name:task.name}];globalThis.listTaskSpaces=globalThis.listSpaces;globalThis.takeOverTaskSpace=async()=>task;globalThis.claimTaskSpace=async()=>task;try{${input.script}\n}catch(e){console.log('SEU_CLI_RESULT '+JSON.stringify({state:'browser_error',reason:String(e)}))}})()`;
const evalResult=await send('Runtime.evaluate',{expression:runner,awaitPromise:true,returnByValue:true,timeout:60000});
if(evalResult.exceptionDetails) console.log('SEU_CLI_RESULT '+JSON.stringify({state:'browser_error',reason:evalResult.exceptionDetails.text||'script_failed'}));
ws.close();

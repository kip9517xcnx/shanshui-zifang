const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const root = path.resolve(__dirname, '..');
const appExe = process.env.APP_EXE || path.join(root, 'bin', 'shanshui.exe');
const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-portable-ui-'));
const password = 'portable-ui-password';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function waitPage(timeout) { const end=Date.now()+timeout; while(Date.now()<end){ try{const r=await fetch('http://127.0.0.1:9222/json');const p=(await r.json()).find(t=>t.type==='page');if(p)return p;}catch(_){} await sleep(250);} throw new Error('CDP timeout'); }
function connect(url){return new Promise((res,rej)=>{const s=new WebSocket(url);s.onopen=()=>res(s);s.onerror=rej;setTimeout(()=>rej(new Error('ws timeout')),5000);});}
function evaluate(s,expr){return new Promise((res,rej)=>{const id=Math.floor(Math.random()*1e9);const l=e=>{const m=JSON.parse(e.data);if(m.id!==id)return;s.removeEventListener('message',l);if(m.result?.exceptionDetails)return rej(new Error(m.result.exceptionDetails.text));res(m.result?.result?.value);};s.addEventListener('message',l);s.send(JSON.stringify({id,method:'Runtime.evaluate',params:{expression:expr,awaitPromise:true,returnByValue:true}}));});}
async function emit(s,name,data){return evaluate(s,`(async()=>{const r=await fetch(window.location.origin+'/wails/runtime',{method:'POST',headers:{'Content-Type':'application/json','x-wails-client-id':window._wails.clientId},body:JSON.stringify({object:3,method:0,args:{name:${JSON.stringify(name)},data:${JSON.stringify(data)}}})});return r.status;})()`);}
async function startApp(){const child=spawn(appExe,[],{windowsHide:true,env:{...process.env,SHANSHUI_TEST:'1',SHANSHUI_DEBUG:'1',SHANSHUI_DATA_DIR:dataDir}});const page=await waitPage(20000);const socket=await connect(page.webSocketDebuggerUrl);for(let i=0;i<60;i++){try{if(await evaluate(socket,'!!(window._wails && window._wails.clientId)'))break;}catch(_){}await sleep(200);}await sleep(800);return{child,socket};}
async function stop(app){if(!app)return;try{app.socket.close();}catch(_){}try{app.child.kill();}catch(_){}await new Promise(r=>{if(app.child.exitCode!==null)return r();app.child.once('exit',r);});await sleep(500);}
const clickText = (selector, text) => `(()=>{const e=[...document.querySelectorAll(${JSON.stringify(selector)})].find(x=>x.textContent.trim()===${JSON.stringify(text)});if(!e)return false;e.click();return true;})()`;
const setInput = (selector, value) => `(()=>{const e=document.querySelector(${JSON.stringify(selector)});if(!e)return false;const s=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set;s.call(e,${JSON.stringify(value)});e.dispatchEvent(new Event('input',{bubbles:true}));return true;})()`;
(async()=>{
 let app; let ok=false;
 try {
  app=await startApp();
  await evaluate(app.socket, clickText('.nav-item','设置'));
  await sleep(500);
  const openClicked=await evaluate(app.socket, `(()=>{const section=[...document.querySelectorAll('section.card')].find(s=>s.textContent.includes('可移植主密码加密'));if(!section)return false;const b=[...section.querySelectorAll('button')].find(x=>x.textContent.trim()==='开启');if(!b)return false;b.click();return true;})()`);
  if(!openClicked) throw new Error('portable enable button not found');
  await sleep(400);
  await evaluate(app.socket, setInput('.portable-modal input[type=password]', password));
  await evaluate(app.socket, clickText('.portable-modal button','确认开启'));
  await sleep(1200);
  const recovery=await evaluate(app.socket, `document.querySelector('.recovery-key')?.textContent || ''`);
  if(!recovery) throw new Error('recovery key not shown');
  const raw=fs.readFileSync(path.join(dataDir,'profiles.dpapi'));
  if(!raw.slice(0,8).toString('utf8').startsWith('SSPORT1')) throw new Error('file is not portable');
  // confirm recovery, then quit gracefully
  await evaluate(app.socket, `(()=>{const c=document.querySelector('.recovery-confirm input');if(c){c.click();}return true;})()`);
  await sleep(200);
  await evaluate(app.socket, `(()=>{const b=[...document.querySelectorAll('.portable-modal button')].find(x=>x.textContent.trim()==='完成');if(b)b.click();return true;})()`);
  await sleep(300);
  await emit(app.socket,'ui:quit',{});
  await new Promise(r=>app.child.once('exit',r)); app=null; await sleep(1000);
  // restart should be locked
  app=await startApp();
  const lockedBody=await evaluate(app.socket,'document.body.innerText');
  if(!lockedBody.includes('解锁可移植密码库')) throw new Error('startup lock not shown');
  await evaluate(app.socket,setInput('.startup-lock input[type=password]',password));
  await evaluate(app.socket,clickText('.startup-lock button','解锁'));
  await sleep(1500);
  const unlockedBody=await evaluate(app.socket,'document.body.innerText');
  if(unlockedBody.includes('解锁可移植密码库')) throw new Error('startup unlock failed');
  // disable via event (bypass UI confirm)
  await emit(app.socket,'portable:disable',{});
  await sleep(1200);
  const afterDisable=fs.readFileSync(path.join(dataDir,'profiles.dpapi'));
  if(afterDisable.slice(0,8).toString('utf8').startsWith('SSPORT1')) throw new Error('file still portable after disable');
  console.log(JSON.stringify({ok:true,recoveryShown:true,startupLocked:true,startupUnlocked:true,disabled:true,dataDir}));
  ok=true;
 } finally {
  if(app)await stop(app);
  if(!ok||process.env.KEEP_DATA) console.error('kept data dir: '+dataDir); else {try{fs.rmSync(dataDir,{recursive:true,force:true});}catch(_){}}
 }
})().catch(e=>{console.error(e);process.exit(1);});

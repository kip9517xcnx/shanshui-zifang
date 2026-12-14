const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const root = path.resolve(__dirname, '..');
const oldExe = process.env.OLD_EXE || path.join(root, 'release', 'shanshui-0.6.1-windows-amd64', 'shanshui.exe');
const newExe = process.env.NEW_EXE || path.join(root, 'release', 'shanshui-0.7.0-windows-amd64', 'shanshui.exe');
const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-m3g-cross-'));
const password = 'cross-version-portable-password';
const tunnelName = '跨版本迁移隧道';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function waitPage(timeout){const end=Date.now()+timeout;while(Date.now()<end){try{const r=await fetch('http://127.0.0.1:9222/json');const p=(await r.json()).find(t=>t.type==='page');if(p)return p;}catch(_){}await sleep(250);}throw new Error('CDP timeout');}
function connect(url){return new Promise((res,rej)=>{const s=new WebSocket(url);s.onopen=()=>res(s);s.onerror=rej;setTimeout(()=>rej(new Error('ws timeout')),5000);});}
function evaluate(s,expr){return new Promise((res,rej)=>{const id=Math.floor(Math.random()*1e9);const l=e=>{const m=JSON.parse(e.data);if(m.id!==id)return;s.removeEventListener('message',l);if(m.result?.exceptionDetails)return rej(new Error(m.result.exceptionDetails.text));res(m.result?.result?.value);};s.addEventListener('message',l);s.send(JSON.stringify({id,method:'Runtime.evaluate',params:{expression:expr,awaitPromise:true,returnByValue:true}}));});}
async function emit(s,name,data){return evaluate(s,`(async()=>{const r=await fetch(window.location.origin+'/wails/runtime',{method:'POST',headers:{'Content-Type':'application/json','x-wails-client-id':window._wails.clientId},body:JSON.stringify({object:3,method:0,args:{name:${JSON.stringify(name)},data:${JSON.stringify(data)}}})});return r.status;})()`);}
const setInput=(sel,val)=>`(()=>{const e=document.querySelector(${JSON.stringify(sel)});if(!e)return false;const s=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set;s.call(e,${JSON.stringify(val)});e.dispatchEvent(new Event('input',{bubbles:true}));return true})()`;
const click=(sel,text)=>`(()=>{const b=[...document.querySelectorAll(${JSON.stringify(sel)})].find(x=>x.textContent.trim()===${JSON.stringify(text)});if(!b)return false;b.click();return true})()`;
async function startApp(exe){const child=spawn(exe,[],{windowsHide:true,env:{...process.env,SHANSHUI_TEST:'1',SHANSHUI_DEBUG:'1',SHANSHUI_DATA_DIR:dataDir}});const page=await waitPage(20000);const socket=await connect(page.webSocketDebuggerUrl);for(let i=0;i<60;i++){try{if(await evaluate(socket,'!!(window._wails && window._wails.clientId)'))break;}catch(_){}await sleep(200);}await sleep(900);return{child,socket};}
async function quit(app){await emit(app.socket,'ui:quit',{});app.socket.close();await new Promise(r=>app.child.once('exit',r));await sleep(1200);}
async function kill(app){try{app.socket.close();}catch(_){}try{app.child.kill();}catch(_){}await new Promise(r=>{if(app.child.exitCode!==null)return r();app.child.once('exit',r);});await sleep(800);}
(async()=>{
 let app; let ok=false;
 try {
  // v0.6.1 creates DPAPI data
  app=await startApp(oldExe);
  await emit(app.socket,'tunnel:save',{id:'cross-tunnel',name:tunnelName,host:'127.0.0.1',port:22,user:'test',authType:'password',password:'secret',forwards:[]});
  await sleep(800);
  let body=await evaluate(app.socket,'document.body.innerText');
  if(!body.includes(tunnelName)) throw new Error('v0.6.1 did not save tunnel');
  await quit(app); app=null;
  // v0.7.0 enables portable on the old DPAPI data
  app=await startApp(newExe);
  await emit(app.socket,'portable:enable',{password});
  await sleep(1500);
  const raw=fs.readFileSync(path.join(dataDir,'profiles.dpapi'));
  if(!raw.slice(0,8).toString().startsWith('SSPORT1')) throw new Error('portable migration failed');
  if(!fs.existsSync(path.join(dataDir,'profiles.dpapi.pre-portable.bak'))) throw new Error('missing pre-portable backup');
  await quit(app); app=null;
  // v0.7.0 restart requires unlock, data preserved
  app=await startApp(newExe);
  body=await evaluate(app.socket,'document.body.innerText');
  if(!body.includes('解锁可移植密码库')) throw new Error('v0.7.0 startup lock missing');
  await evaluate(app.socket,setInput('.startup-lock input[type=password]',password));
  await evaluate(app.socket,click('.startup-lock button','解锁'));
  await sleep(1800);
  body=await evaluate(app.socket,'document.body.innerText');
  if(!body.includes(tunnelName)) throw new Error('tunnel missing after portable unlock');
  await quit(app); app=null;
  // restore pre-portable DPAPI backup and launch v0.6.1 again
  fs.copyFileSync(path.join(dataDir,'profiles.dpapi.pre-portable.bak'), path.join(dataDir,'profiles.dpapi'));
  app=await startApp(oldExe);
  body=await evaluate(app.socket,'document.body.innerText');
  if(body.includes('解锁可移植密码库')) throw new Error('old version unexpectedly locked');
  if(!body.includes(tunnelName)) throw new Error('tunnel missing after rollback');
  console.log(JSON.stringify({ok:true,oldToNew:true,newLock:true,newDataPreserved:true,rollbackToOld:true,dataDir}));
  ok=true;
 } finally {
  if(app) await kill(app);
  if(!ok||process.env.KEEP_DATA) console.error('kept data dir: '+dataDir); else {try{fs.rmSync(dataDir,{recursive:true,force:true});}catch(_){}}
 }
})().catch(e=>{console.error(e);process.exit(1);});

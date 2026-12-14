const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const net = require('net');
const path = require('path');
const root = path.resolve(__dirname, '..');
const appExe = process.env.APP_EXE || path.join(root, 'release', 'shanshui-0.6.1-windows-amd64', 'shanshui.exe');
const host = process.env.SSH_HOST || '';
const user = process.env.SSH_USER || '';
const password = process.env.SSH_PASSWORD || '';
const fingerprint = process.env.SSH_FINGERPRINT || '';
const remotePort = Number(process.env.REMOTE_SSH_PORT || '22');
const localPort = Number(process.env.LOCAL_FORWARD_PORT || '19094');
const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-autoconnect-'));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function waitPage(timeout) { const end=Date.now()+timeout; while(Date.now()<end){ try{ const r=await fetch('http://127.0.0.1:9222/json'); const p=(await r.json()).find(t=>t.type==='page'); if(p)return p; }catch(_){} await sleep(250);} throw new Error('CDP timeout'); }
function connect(url){ return new Promise((res,rej)=>{ const s=new WebSocket(url); s.onopen=()=>res(s); s.onerror=rej; setTimeout(()=>rej(new Error('ws timeout')),5000); }); }
function evaluate(s,expr){ return new Promise((res,rej)=>{ const id=Math.floor(Math.random()*1e9); const l=(e)=>{const m=JSON.parse(e.data); if(m.id!==id)return; s.removeEventListener('message',l); if(m.result?.exceptionDetails)return rej(new Error(m.result.exceptionDetails.text)); res(m.result?.result?.value);}; s.addEventListener('message',l); s.send(JSON.stringify({id,method:'Runtime.evaluate',params:{expression:expr,awaitPromise:true,returnByValue:true}})); }); }
async function emit(s,name,data){ return evaluate(s,`(async()=>{const r=await fetch(window.location.origin+'/wails/runtime',{method:'POST',headers:{'Content-Type':'application/json','x-wails-client-id':window._wails.clientId},body:JSON.stringify({object:3,method:0,args:{name:${JSON.stringify(name)},data:${JSON.stringify(data)}}})});return r.status;})()`); }
function probeBanner(){ return new Promise((res)=>{ const s=net.connect({host:'127.0.0.1',port:localPort},()=>{}); let got=''; s.setTimeout(1500); s.on('data',(d)=>{ got+=d.toString('utf8'); if(got.startsWith('SSH-')) { s.destroy(); res(got.trim()); } }); s.on('timeout',()=>{s.destroy();res('');}); s.on('error',()=>res('')); }); }
async function startApp(){ const c=spawn(appExe,[],{windowsHide:true,env:{...process.env,SHANSHUI_TEST:'1',SHANSHUI_DEBUG:'1',SHANSHUI_DATA_DIR:dataDir}}); const page=await waitPage(20000); const s=await connect(page.webSocketDebuggerUrl); for(let i=0;i<60;i++){ try{ if(await evaluate(s,'!!(window._wails && window._wails.clientId)')) break; }catch(_){} await sleep(200);} return {child:c,socket:s}; }
async function stopAndWait(child){ if(child.exitCode!==null)return; const done=new Promise(r=>child.once('exit',r)); try{child.kill();}catch(_){} await Promise.race([done,sleep(3000)]); await sleep(500); }
(async()=>{
 if(!host||!user||!password||!fingerprint) throw new Error('SSH_HOST/USER/PASSWORD/FINGERPRINT required');
 let first, second; let ok=false;
 try {
  first=await startApp();
  await emit(first.socket,'tunnel:save',{id:'auto-ssh',name:'自动重连测试',host,port:22,user,authType:'password',password,forwards:[{localPort,remoteHost:'127.0.0.1',remotePort}]});
  await sleep(300); await emit(first.socket,'tunnel:start',{id:'auto-ssh'});
  let banner=''; for(let i=0;i<30;i++){ await emit(first.socket,'hostkey:confirm',{id:'auto-ssh',fingerprint}); await sleep(400); banner=await probeBanner(); if(banner) break; }
  if(!banner) throw new Error('initial forward failed');
  const beforeQuit=fs.readFileSync(path.join(dataDir,'logs','app.log'),'utf8');
  await emit(first.socket,'ui:quit',{}); first.socket.close(); await new Promise(r=>first.child.once('exit',r)); first=null; await sleep(1500);
  const storeFlagLog=beforeQuit.includes('tunnel auto-ssh status=connected');
  second=await startApp();
  let secondBanner=''; for(let i=0;i<40;i++){ secondBanner=await probeBanner(); if(secondBanner) break; await sleep(500); }
  await sleep(800);
  const log=fs.readFileSync(path.join(dataDir,'logs','app.log'),'utf8');
  const result={ok:!!secondBanner,beforeQuitConnected:storeFlagLog,restoredBanner:secondBanner.slice(0,20),autoConnectLog:log.includes('auto-connect started: auto-ssh'),dataDir};
  console.log(JSON.stringify(result)); ok=!!secondBanner;
 } finally {
  try{ first?.socket?.close(); }catch(_){}
  try{ second?.socket?.close(); }catch(_){}
  if(first)await stopAndWait(first.child); if(second)await stopAndWait(second.child);
  if(!ok||process.env.KEEP_DATA) console.error('kept data dir: '+dataDir); else { try{fs.rmSync(dataDir,{recursive:true,force:true});}catch(_){} }
 }
})().catch(e=>{console.error(e);process.exit(1);});

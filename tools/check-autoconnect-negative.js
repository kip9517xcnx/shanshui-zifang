const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const net = require('net');
const path = require('path');
const root = path.resolve(__dirname, '..');
const appExe = process.env.APP_EXE || path.join(root, 'bin', 'shanshui.exe');
const host = process.env.SSH_HOST || '';
const user = process.env.SSH_USER || '';
const keyPath = process.env.SSH_KEY || '';
const localPort = Number(process.env.LOCAL_FORWARD_PORT || '19104');
const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-autoconnect-negative-'));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function waitPage(timeout){const end=Date.now()+timeout;while(Date.now()<end){try{const r=await fetch('http://127.0.0.1:9222/json');const p=(await r.json()).find(t=>t.type==='page');if(p)return p;}catch(_){}await sleep(250);}throw new Error('CDP timeout');}
function connect(url){return new Promise((res,rej)=>{const s=new WebSocket(url);s.onopen=()=>res(s);s.onerror=rej;setTimeout(()=>rej(new Error('ws timeout')),5000);});}
function evaluate(s,expr){return new Promise((res,rej)=>{const id=Math.floor(Math.random()*1e9);const l=e=>{const m=JSON.parse(e.data);if(m.id!==id)return;s.removeEventListener('message',l);if(m.result?.exceptionDetails)return rej(new Error(m.result.exceptionDetails.text));res(m.result?.result?.value);};s.addEventListener('message',l);s.send(JSON.stringify({id,method:'Runtime.evaluate',params:{expression:expr,awaitPromise:true,returnByValue:true}}));});}
async function emit(s,name,data){return evaluate(s,`(async()=>{const r=await fetch(window.location.origin+'/wails/runtime',{method:'POST',headers:{'Content-Type':'application/json','x-wails-client-id':window._wails.clientId},body:JSON.stringify({object:3,method:0,args:{name:${JSON.stringify(name)},data:${JSON.stringify(data)}}})});return r.status;})()`);}
function banner(){return new Promise(res=>{const s=net.connect({host:'127.0.0.1',port:localPort});let got='';s.setTimeout(1200);s.on('data',d=>{got+=d.toString();if(got.startsWith('SSH-')){s.destroy();res(got.trim())}});s.on('timeout',()=>{s.destroy();res('')});s.on('error',()=>res(''))})}
async function startApp(){const child=spawn(appExe,[],{windowsHide:true,env:{...process.env,SHANSHUI_TEST:'1',SHANSHUI_DEBUG:'1',SHANSHUI_DATA_DIR:dataDir}});const page=await waitPage(20000);const socket=await connect(page.webSocketDebuggerUrl);for(let i=0;i<60;i++){try{if(await evaluate(socket,'!!(window._wails && window._wails.clientId)'))break;}catch(_){}await sleep(200);}await sleep(900);return{child,socket};}
async function quit(app){await emit(app.socket,'ui:quit',{});app.socket.close();await new Promise(r=>app.child.once('exit',r));await sleep(1200);}
async function kill(app){try{app.socket.close();}catch(_){}try{app.child.kill();}catch(_){}await new Promise(r=>{if(app.child.exitCode!==null)return r();app.child.once('exit',r);});await sleep(700);}
(async()=>{let app;let ok=false;try{
 app=await startApp();
 await emit(app.socket,'tunnel:save',{id:'never-started',name:'未启动隧道',host,port:22,user,authType:'key',keyPath,forwards:[{localPort,remoteHost:'127.0.0.1',remotePort:22}]});
 await sleep(800);
 await quit(app);app=null;
 app=await startApp();
 await sleep(5000);
 const forwarded=await banner();
 const log=fs.readFileSync(path.join(dataDir,'logs','app.log'),'utf8');
 const result={ok:!forwarded && !log.includes('auto-connect started: never-started'),forwardedBanner:forwarded,autoConnectLog:log.includes('auto-connect started: never-started'),dataDir};
 console.log(JSON.stringify(result));ok=result.ok;
 if(!ok) throw new Error('stopped tunnel auto-connected');
}finally{if(app)await kill(app);if(!ok||process.env.KEEP_DATA)console.error('kept data dir: '+dataDir);else{try{fs.rmSync(dataDir,{recursive:true,force:true});}catch(_){}}}})().catch(e=>{console.error(e);process.exit(1)});

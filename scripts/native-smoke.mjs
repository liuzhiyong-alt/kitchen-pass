// 真实 Windows Wails 应用验收：只连接本次启动的 WebView2，使用离线临时目录。
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { once } from 'node:events';
import { mkdtemp, mkdir, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const exe=process.argv[2];if(!exe)throw new Error('用法: node scripts/native-smoke.mjs <exe> [截图目录]');
const evidence=process.argv[3];
async function freePort(){const s=createServer();s.listen(0,'127.0.0.1');await once(s,'listening');const p=s.address().port;await new Promise(r=>s.close(r));return p;}
const port=await freePort(), debug=await freePort();
const dir=await mkdtemp(join(tmpdir(),'kp-native-'));const base=`http://127.0.0.1:${port}`;
const child=spawn(exe,['--offline','--data-dir',dir,'--port',String(port)],{env:{...process.env,KITCHEN_PASS_TEST_DEBUG_PORT:String(debug),KITCHEN_PASS_TEST_WEBVIEW_DIR:join(dir,'webview')},stdio:['ignore','pipe','inherit']});
const exit=once(child,'exit');let socket;
// 只在本次应用真实可见目标出现后才连接调试端点。
async function until(fn,label){for(let i=0;i<200;i++){try{const value=await fn();if(value)return value;}catch{}if(child.exitCode!==null)break;await delay(100);}throw new Error('等待失败：'+label);}
try{
 const target=await until(async()=>{const pages=await(await fetch(`http://127.0.0.1:${debug}/json/list`,{signal:AbortSignal.timeout(1000)})).json();return pages.find(p=>p.type==='page'&&p.url.startsWith(base));},'WebView2 正式页面');
 socket=new WebSocket(target.webSocketDebuggerUrl);await new Promise((resolve,reject)=>{socket.onopen=resolve;socket.onerror=reject;});
 let id=0;const pending=new Map(),errors=[];
 socket.onmessage=e=>{const m=JSON.parse(e.data);if(m.method==='Runtime.exceptionThrown')errors.push(m.params.exceptionDetails);if(m.id){const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result);}};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const key=++id;pending.set(key,{resolve,reject});socket.send(JSON.stringify({id:key,method,params}));});
 const evaluate=async expression=>{const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});assert.ok(!r.exceptionDetails);return r.result.value;};
 await send('Runtime.enable');await send('Page.enable');
 await until(()=>evaluate('document.querySelector("#topListenTxt")?.textContent.includes("未连接")'),'总览真实离线状态');
 const shot=async name=>{if(!evidence)return;await mkdir(evidence,{recursive:true});const {data}=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(evidence,`${name}.png`),Buffer.from(data,'base64'));};
 for(const [i,view] of ['overview','activity','feishu','mcp','settings'].entries()){
  await evaluate(`document.querySelector('.side-item[data-view="${view}"]').click()`);await until(()=>evaluate(`!document.getElementById('view-${view}').hidden`),view);await delay(300);await shot(`${i+1}-${view}`);console.log(`WebView2 ${view} 页面通过`);
 }
 await evaluate('document.querySelector("#themeBtn").click()');await until(()=>evaluate('document.documentElement.dataset.theme==="dark"'),'实际主题保存');const settings=await(await fetch(base+'/api/settings')).json();assert.equal(settings.ui.theme,'dark');await shot('06-dark');
 assert.equal(errors.length,0,JSON.stringify(errors));
 const quit=await fetch(base+'/api/app/quit',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'});assert.equal(quit.status,200);const [code]=await Promise.race([exit,delay(10000).then(()=>{throw new Error('退出超时');})]);assert.equal(code,0);console.log('真实 Wails 应用退出状态 0');
}finally{socket?.close();if(child.exitCode===null){child.kill();await exit;}await rm(dir,{recursive:true,force:true,maxRetries:5,retryDelay:100}).catch(()=>{});}

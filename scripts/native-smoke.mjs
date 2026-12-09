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
const timeout=setTimeout(()=>child.kill(),60000);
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
 const second=spawn(exe,['--offline','--data-dir',dir],{stdio:'ignore'});const [secondCode]=await once(second,'exit');assert.equal(secondCode,0);assert.equal(child.exitCode,null);console.log('第二实例唤醒已有窗口并退出');
 const shot=async name=>{if(!evidence)return;await mkdir(evidence,{recursive:true});const {data}=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(evidence,`${name}.png`),Buffer.from(data,'base64'));};
 for(const [i,view] of ['overview','activity','feishu','mcp','settings'].entries()){
  await evaluate(`document.querySelector('.side-item[data-view="${view}"]').click()`);await until(()=>evaluate(`!document.getElementById('view-${view}').hidden`),view);await delay(300);await shot(`${i+1}-${view}`);console.log(`WebView2 ${view} 页面通过`);
 }
 await evaluate('document.querySelector("#themeBtn").click()');await until(()=>evaluate('document.documentElement.dataset.theme==="dark"'),'实际主题保存');const settings=await(await fetch(base+'/api/settings')).json();assert.equal(settings.ui.theme,'dark');await shot('06-dark');
 // 在离线临时配置中准备测试草稿，使用真实 MCP 发起、真实 UI 拒绝，不连接飞书。
 const post=async(path,body,method='POST',headers={})=>fetch(base+path,{method,headers:{'Content-Type':'application/json',...headers},body:JSON.stringify(body),signal:AbortSignal.timeout(10000)});
 assert.equal((await post('/api/feishu/credentials',{app_id:'offline_test',app_secret:'test-only',bot_name:'离线测试'},'PUT')).status,200);
 assert.equal((await post('/api/feishu/team/import',{allowed_groups:[{id:'oc_test',name:'离线验收群',enabled:true}],colleagues:[{id:'member',name:'测试同事',bot_name:'测试AI',bot_open_id:'ou_test'}]})).status,200);
 let session='';const rpc=async(method,params,id)=>{const r=await post('/mcp',{jsonrpc:'2.0',method,...(params===undefined?{}:{params}),...(id===undefined?{}:{id})},'POST',{Accept:'application/json, text/event-stream',...(session?{'Mcp-Session-Id':session,'MCP-Protocol-Version':'2025-06-18'}:{})});if(method==='initialize')session=r.headers.get('Mcp-Session-Id');return id===undefined?undefined:r.json();};
 await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'native-smoke',version:'1'}},1);assert.ok(session);await rpc('notifications/initialized');
 const rejected=rpc('tools/call',{name:'feishu_ask_colleague',arguments:{colleagues:['测试同事'],title:'仅离线验收',question:'此消息不会发送',chat_id:'oc_test'}},2);
 await evaluate('document.querySelector(\'.side-item[data-view="overview"]\').click()');await until(()=>evaluate('document.getElementById("approvalList").textContent.includes("此消息不会发送")'),'审批卡片实际显示');await shot('07-approval');
 await evaluate('document.querySelector(\'[data-allow="false"]\').click()');await until(()=>evaluate('document.getElementById("approvalList").hidden'),'审批拒绝');assert.equal((await rejected).result.isError,true);console.log('WebView2 真实审批拒绝通过');
 assert.equal(errors.length,0,JSON.stringify(errors));
 const quit=await fetch(base+'/api/app/quit',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'});assert.equal(quit.status,200);const [code]=await Promise.race([exit,delay(10000).then(()=>{throw new Error('退出超时');})]);assert.equal(code,0);console.log('真实 Wails 应用退出状态 0');
}finally{clearTimeout(timeout);socket?.close();if(child.exitCode===null){child.kill();await exit;}await rm(dir,{recursive:true,force:true,maxRetries:5,retryDelay:100}).catch(()=>{});}

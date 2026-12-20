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
 await until(()=>evaluate('/未连接|未配置凭证/.test(document.querySelector("#topListenTxt")?.textContent||"")'),'总览真实离线状态');
 const second=spawn(exe,['--offline','--data-dir',dir],{stdio:'ignore'});const [secondCode]=await once(second,'exit');assert.equal(secondCode,0);assert.equal(child.exitCode,null);console.log('第二实例唤醒已有窗口并退出');
 const shot=async name=>{if(!evidence)return;await mkdir(evidence,{recursive:true});const {data}=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(evidence,`${name}.png`),Buffer.from(data,'base64'));};
 for(const [i,view] of ['overview','activity','feishu','mcp','settings'].entries()){
  await evaluate(`document.querySelector('.side-item[data-view="${view}"]').click()`);await until(()=>evaluate(`!document.getElementById('view-${view}').hidden`),view);await delay(300);await shot(`${i+1}-${view}`);console.log(`WebView2 ${view} 页面通过`);
 }
 await evaluate('document.querySelector("#themeBtn").click()');await until(()=>evaluate('document.documentElement.dataset.theme==="dark"'),'实际主题保存');const settings=await(await fetch(base+'/api/settings')).json();assert.equal(settings.ui.theme,'dark');await shot('06-dark');
 for(const tab of ['runner','guard','general','update']){await evaluate(`document.querySelector('[data-set-tab="${tab}"]').click()`);await until(()=>evaluate(`document.querySelector('#settingsSubNav .cur').dataset.setTab==='${tab}' && [...document.querySelectorAll('.set-panel:not([hidden])')].map(p=>p.dataset.panel).join('')==='${tab}'`),'设置分组 '+tab);await shot(`06-settings-${tab}`);}
 await evaluate('document.querySelector(\'.side-item[data-view="overview"]\').click()');await evaluate('document.querySelector(\'.side-item[data-view="settings"]\').click()');assert.equal(await evaluate('document.querySelector(".set-panel:not([hidden])").dataset.panel'), 'update');console.log('UI-08 PASS：原生设置四个分组及重入同步');
 // UI-11：实际 WebView2 的非法端口输入应恢复，不写入真实配置。
 await evaluate('document.querySelector(\'.side-item[data-view="mcp"]\').click()');
 const savedPort=await evaluate('document.querySelector("#mcpPort").value');
 await evaluate('(()=>{const e=document.querySelector("#mcpPort");e.focus();e.value="65536";e.dispatchEvent(new Event("change",{bubbles:true}));})()');
 await until(()=>evaluate(`document.querySelector("#mcpPort").value===${JSON.stringify(savedPort)}`),'非法 MCP 端口恢复');
 await shot('08-invalid-port'); console.log('UI-11 PASS：非法端口输入恢复为已保存值 '+savedPort);
 // UI-12：未配置时直接从真实总览进入凭证弹窗，且没有写入操作。
 await evaluate('document.querySelector(\'.side-item[data-view="overview"]\').click()');
 assert.match(await evaluate('document.querySelector("#topListenTxt").textContent'),/未配置凭证/);
 await evaluate('document.querySelector("#openFeishuModalFromOv").click()');
 await until(()=>evaluate('!document.querySelector("#feishuModal").hidden && document.querySelector("#feishuModal").contains(document.activeElement)'),'首次配置弹窗');
 await shot('08-first-credential');await evaluate('document.querySelector(\'#feishuModal [data-close-modal="feishuModal"]\').click()');console.log('UI-12 PASS：总览未配置提示及配置入口实际打开凭证弹窗');
 // 在离线临时配置中准备测试草稿，使用真实 MCP 发起、真实 UI 拒绝，不连接飞书。
 const post=async(path,body,method='POST',headers={})=>fetch(base+path,{method,headers:{'Content-Type':'application/json',...headers},body:JSON.stringify(body),signal:AbortSignal.timeout(10000)});
 assert.equal((await post('/api/feishu/credentials',{app_id:'offline_test',app_secret:'test-only',bot_name:'离线测试'},'PUT')).status,200);
 assert.equal((await post('/api/feishu/team/import',{allowed_groups:[{id:'oc_test',name:'离线验收群',enabled:true},{id:'oc_removed',name:'待移除群',enabled:false}],colleagues:[{id:'member',name:'测试同事',bot_name:'测试AI',bot_open_id:'ou_test'}]})).status,200);
 // UI-03/05/06：使用真正的 WebView 模态弹窗、文件输入及真实持久化配置验证删除和覆盖保护。
 const team=async()=>{const r=await fetch(base+'/api/feishu');assert.equal(r.status,200);return r.json();};
 await send('Page.reload'); await until(()=>evaluate('document.querySelector("#topListenTxt")?.textContent.includes("未连接")'),'重载真实配置');
 await evaluate('document.querySelector(\'.side-item[data-view="feishu"]\').click()');
 await until(()=>evaluate('document.querySelector("[data-delete-member]")'),'真实成员已加载');
 await evaluate('document.querySelector("[data-delete-member]").focus();document.querySelector("[data-delete-member]").click()');
 await until(()=>evaluate('!document.querySelector("#confirmModal").hidden && document.querySelector("#confirmModal").contains(document.activeElement)'),'删除确认及焦点');
 await shot('09-delete-confirm');
 assert.equal((await team()).colleagues.length,1);await evaluate('document.querySelector(\'#confirmModal .bar [data-close-modal="confirmModal"]\').click()');
 await until(()=>evaluate('document.querySelector("#confirmModal").hidden'),'取消删除');assert.equal((await team()).colleagues.length,1);
 await evaluate('document.querySelector("[data-delete-member]").click()');await evaluate('document.querySelector("#confirmAction").click()');
 await until(async()=>!(await team()).colleagues?.length,'确认删除真实成员');console.log('UI-03/06 PASS：删除确认可取消，确认后持久化删除，焦点位于弹窗');
 const importPath=join(dir,'team-import.json');
 await writeFile(importPath,JSON.stringify({allowed_groups:[{id:'oc_test',name:'离线验收群（新名称）',enabled:true},{id:'oc_added',name:'新增群',enabled:false}],colleagues:[{id:'replacement',name:'测试同事',bot_name:'测试AI',bot_open_id:'ou_test'}]}));
 const {root}=await send('DOM.getDocument');const input=await send('DOM.querySelector',{nodeId:root.nodeId,selector:'#teamImportFile'});assert.ok(input.nodeId);
 await send('DOM.setFileInputFiles',{nodeId:input.nodeId,files:[importPath]});
 await until(()=>evaluate('!document.querySelector("#confirmModal").hidden && document.querySelector("#confirmDetails").textContent.includes("新增")'),'导入预览');
 assert.equal((await team()).colleagues?.length||0,0);const preview=await evaluate('document.querySelector("#confirmDetails").textContent');assert.match(preview,/新增 1/);assert.match(preview,/替换 1/);assert.match(preview,/移除 1/);await shot('10-import-preview');
 await evaluate('document.querySelector(\'#confirmModal .bar [data-close-modal="confirmModal"]\').click()');await until(()=>evaluate('document.querySelector("#confirmModal").hidden'),'取消导入');assert.equal((await team()).colleagues?.length||0,0);
 await send('DOM.setFileInputFiles',{nodeId:input.nodeId,files:[importPath]});await until(()=>evaluate('!document.querySelector("#confirmModal").hidden'),'再次预览导入');
 await evaluate('document.querySelector("#confirmAction").click()');await until(async()=> (await team()).colleagues?.[0]?.name==='测试同事','确认导入实际持久化');
 assert.deepEqual((await team()).allowed_groups.map(g=>g.id).sort(),['oc_added','oc_test']);assert.equal((await team()).allowed_groups.find(g=>g.id==='oc_test').name,'离线验收群（新名称）');
 console.log('UI-05 PASS：真实文件输入展示新增、替换及移除；预览及取消均未写入，确认后真实配置生效');
 let session='';const rpc=async(method,params,id)=>{const r=await post('/mcp',{jsonrpc:'2.0',method,...(params===undefined?{}:{params}),...(id===undefined?{}:{id})},'POST',{Accept:'application/json, text/event-stream',...(session?{'Mcp-Session-Id':session,'MCP-Protocol-Version':'2025-06-18'}:{})});if(method==='initialize')session=r.headers.get('Mcp-Session-Id');return id===undefined?undefined:r.json();};
 await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'native-smoke',version:'1'}},1);assert.ok(session);await rpc('notifications/initialized');
 const rejected=rpc('tools/call',{name:'feishu_ask_colleague',arguments:{colleagues:['测试同事'],title:'仅离线验收',question:'此消息不会发送',chat_id:'oc_test'}},2);
 await until(()=>evaluate('!document.querySelector("#approvalPill").hidden && /1/.test(document.querySelector("#approvalPill").textContent)'),'非总览审批持久入口');await shot('11-approval-global');
 await evaluate('document.querySelector("#approvalPill").click()');await until(()=>evaluate('!document.querySelector("#view-overview").hidden && document.getElementById("approvalList").textContent.includes("此消息不会发送")'),'审批卡片实际显示');await shot('07-approval');
 // 同一面板还展示历史回执，拒绝后核对原请求已离开队列且无法重试。
 const approvalID=await evaluate(`document.querySelector('[data-allow="false"]').dataset.approval`);
 await evaluate(`document.querySelector('[data-allow="false"]').click()`);
 await until(()=>evaluate(`document.getElementById("approvalPill").hidden &&
   !document.querySelector("#approvalList [data-approval]") &&
   !document.getElementById("approvalList").hidden &&
   document.getElementById("approvalList").textContent.includes(${JSON.stringify('发送 #'+approvalID.slice(-6)+' · 已拒绝')})`),'审批拒绝与对应回执');
 assert.equal((await rejected).result.isError,true);
 const overview=await (await fetch(base+'/api/overview')).json();
 assert.equal(overview.pending,0);
 assert.equal(overview.approvals?.length??0,0);
 assert.equal(overview.approval_results.length,1);
 const [receipt]=overview.approval_results;
 assert.equal(receipt.id,approvalID);
 assert.equal(receipt.status,'rejected');
 assert.equal(receipt.retryable,false);
 console.log('UI-16 PASS：WebView2 审批跳转、拒绝、清空待办及同一编号不可重试的回执通过');
 assert.equal(errors.length,0,JSON.stringify(errors));
 const quit=await fetch(base+'/api/app/quit',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'});assert.equal(quit.status,200);const [code]=await Promise.race([exit,delay(10000).then(()=>{throw new Error('退出超时');})]);assert.equal(code,0);console.log('真实 Wails 应用退出状态 0');
}finally{clearTimeout(timeout);socket?.close();if(child.exitCode===null){child.kill();await exit;}await rm(dir,{recursive:true,force:true,maxRetries:5,retryDelay:100}).catch(()=>{});}

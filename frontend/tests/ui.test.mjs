// 使用 Node 24 与本机 Chromium 的 CDP，启动纯本地 API/SSE 测试服务，不访问飞书或 T3。
// 运行：mise exec -- node --test frontend/tests/ui.test.mjs
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createServer } from 'node:http';
import { spawn } from 'node:child_process';
import { existsSync } from 'node:fs';
import { mkdtemp, readFile, writeFile, mkdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const assets = new URL('../',import.meta.url);
const fixture = '<b>外部文字</b>';
const topic = {feishu_thread_id:'topic/test',chat_id:'chat1',chat_name:'测试群',root_message_id:'om_test',topic_title:fixture,participants_summary:'成员甲',t3_thread_id:'local1',consecutive_bot_turns:4,last_duration_ms:1200,status:'escalated',updated_at:1700000000};
const other = {...topic,feishu_thread_id:'topic2',topic_title:'另一话题',consecutive_bot_turns:1,status:'done',last_duration_ms:400};
const member = {id:'member1',name:'成员甲',aliases:['甲'],bot_name:'甲-AI',bot_open_id:'ou_bot',user_open_id:'ou_user'};
const groups = [{id:'chat1',name:'测试群',enabled:true}];
const team = [member];
const overview = {mode:'full',listening:true,feishu_connected:true,t3_ready:true,t3_port:43210,mcp_url:'http://127.0.0.1:18900/mcp',topics_today:2,average_duration_ms:800,noise_count:3,escalated:1,active:0};
const settings = {mode:'full',listening:true,runner:{type:'t3',t3_port:0,t3_origin:''},guard:{max_bot_turns:4,timeout_seconds:300,system_prompt:'只读'},ui:{theme:'light',navigation:'side',auto_start:true,reduce_motion:false,check_before_quit:true},update:{auto_check:true,auto_download:true,auto_restart:false,mirror_prefix:'',custom_feed_url:''}};
const feishu = {app_id:'cli_test',has_secret:true,bot_name:'本机机器人',bot_open_id:'ou_self',allowed_groups:groups,colleagues:team};
const mcp = {bind:'127.0.0.1',port:18900,url:overview.mcp_url,tools:[{name:'read_thread',description:'读取话题'}],logs:[]};
const update = {current_version:'1.0.0',new_version:'',status:'latest',progress:0};
const requests = [];
const clients = new Set();
let rejectPause = true;
let rejectSecret = true;

// API 契约替身仅在本地维护内存状态，返回与正式 API 相同形状的对象。
async function serve(req,res) {
  const path = new URL(req.url,'http://localhost').pathname;
  const chunks = [];
  for await (const chunk of req) chunks.push(chunk);
  const raw = Buffer.concat(chunks).toString();
  const body = raw ? JSON.parse(raw) : undefined;
  const json = (value,status=200) => {res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
  if (path === '/api/events') {
    res.writeHead(200,{'Content-Type':'text/event-stream','Cache-Control':'no-cache'}); res.write(': ready\n\n'); clients.add(res); req.on('close',() => clients.delete(res)); return;
  }
  if (!path.startsWith('/api/')) {
    const file = path === '/' ? 'index.html' : path.slice(1);
    const types = {html:'text/html; charset=utf-8',css:'text/css; charset=utf-8',js:'text/javascript; charset=utf-8'};
    if (!/^(?:index\.html|scripts\/[a-z]+\.js|styles\/[a-z]+\.css)$/.test(file)) return json({error:'not found'},404);
    try {res.writeHead(200,{'Content-Type':types[file.split('.').pop()]});res.end(await readFile(new URL(file,assets)));} catch {res.end();} return;
  }
  requests.push({path,method:req.method,body});
  const data = {'/api/overview':overview,'/api/topics':[topic,other],'/api/feishu':feishu,'/api/settings':settings,'/api/mcp/status':mcp,'/api/update/status':update,'/api/topics/topic%2Ftest/messages':[{role:'peer-human',sender_name:'成员甲',content:fixture,created_at:1700000000}]};
  if (req.method === 'GET' && data[path]) return json(data[path]);
  if (path === '/api/app/open') return json(body.target==='release' ? {url:'https://github.com/liuzhiyong-alt/kitchen-pass/releases/latest'} : {opened:true});
  if (path === '/api/listen') {Object.assign(overview,body);Object.assign(settings,body);return json({});}
  if (path === '/api/topics/topic%2Ftest/reset-turns') {topic.consecutive_bot_turns=0;topic.status='active';return json({});}
  if (path === '/api/topics/topic%2Ftest/pause') {if(rejectPause)return json({error:'拒绝暂停'},400);topic.status='paused';return json({});}
  if (path === '/api/settings' && req.method === 'PUT') {for(const [key,patch] of Object.entries(body)) Object.assign(settings[key],patch);return json({});}
  if (path === '/api/feishu/credentials') {if(rejectSecret)return json({error:body.app_secret},400);feishu.app_id=body.app_id;feishu.bot_name=body.bot_name;return json({});}
  if (path === '/api/feishu/groups/chat1') {groups[0].enabled=body.enabled;return json({});}
  if (path === '/api/feishu/team' && req.method === 'POST') {team.push({...body,id:'member2'});return json({});}
  if (path === '/api/mcp/config') {Object.assign(mcp,body);return json({});}
  if (path === '/api/update/check') {update.status='found';update.new_version='1.1.0';return json({});}
  if (path === '/api/update/dismiss') {update.hidden=true;return json({});}
  if (path === '/api/app/quit') return json({error:'有活跃话题',active:[topic]},409);
  return json({error:'未实现的测试路由'},404);
}
function emit(name) { for(const res of clients) res.write(`event: ${name}\ndata: {}\n\n`); }

// 轮询实际可观察 DOM 状态，超时会失败并打印最后一次结果。
async function until(fn, description) {
  let result;
  for(let i=0;i<120;i++) {result=await fn();if(result)return result;await delay(50);}
  assert.fail(`等待超时：${description}（${JSON.stringify(result)}）`);
}
function chromiumPath() {
  return [process.env.CHROMIUM_PATH,'C:/Program Files/Google/Chrome/Application/chrome.exe','C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe','/usr/bin/chromium','/usr/bin/google-chrome'].find(p => p && existsSync(p));
}

// CDP 客户端仅连接当前测试进程创建的浏览器和页面。
async function connect(url) {
  const socket = new WebSocket(url);
  await new Promise((resolve,reject)=>{socket.addEventListener('open',resolve,{once:true});socket.addEventListener('error',reject,{once:true});});
  let next=0;
  const pending=new Map();
  const errors=[];
  socket.addEventListener('message',e=>{ const m=JSON.parse(e.data);if(m.method==='Runtime.exceptionThrown')errors.push(m.params.exceptionDetails);if(m.id){const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result);} });
  const send = (method,params={}) => new Promise((resolve,reject)=>{const id=++next;pending.set(id,{resolve,reject});socket.send(JSON.stringify({id,method,params}));});
  const evaluate = async expression => {const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});assert.ok(!r.exceptionDetails,JSON.stringify(r.exceptionDetails));return r.result.value;};
  await send('Runtime.enable'); await send('Page.enable');
  return {send,evaluate,errors,close:()=>socket.close()};
}

test('五页真实浏览器交互、SSE、失败反馈及凭证脱敏', {timeout:90000}, async t => {
  const binary = chromiumPath(); assert.ok(binary,'请指定 CHROMIUM_PATH');
  const server = createServer((req,res)=>serve(req,res).catch(e=>{res.writeHead(500);res.end(String(e));}));
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
  const profile = await mkdtemp(join(tmpdir(),'kp-ui-'));
  const proc = spawn(binary,['--headless','--disable-gpu','--no-first-run','--no-default-browser-check','--remote-debugging-port=0',`--user-data-dir=${profile}`,'about:blank'],{stdio:'ignore'});
  let cdp;
  t.after(async()=>{cdp?.close();proc.kill();for(const res of clients)res.end();server.closeAllConnections();await new Promise(resolve=>server.close(resolve));await delay(300);await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:100}).catch(()=>{});});
  const portFile = join(profile,'DevToolsActivePort');
  await until(()=>existsSync(portFile),'Chromium 启动');
  const port = (await readFile(portFile,'utf8')).split('\n')[0];
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  cdp = await connect(targets.find(t=>t.type==='page').webSocketDebuggerUrl);
  const {send,evaluate}=cdp;
  await send('Emulation.setDeviceMetricsOverride',{width:1000,height:760,deviceScaleFactor:1,mobile:false});
  await send('Page.navigate',{url:`http://127.0.0.1:${server.address().port}/`});
  // 保存期间真实控件禁用，应等待上一笔写入和重新读取完成后再发起下一次操作。
  const click = async selector => {await until(()=>evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(selector)});return !!e&&!e.disabled})()`),`${selector} 可用`);return evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);};
  const txt = selector => evaluate(`document.querySelector(${JSON.stringify(selector)})?.textContent || ''`);
  const waitText = (selector,text) => until(async()=> (await txt(selector)).includes(text),`${selector} 包含 ${text}`);
  const setInput = (selector,val,event='change') => evaluate(`{const el=document.querySelector(${JSON.stringify(selector)});el.value=${JSON.stringify(val)};el.dispatchEvent(new Event(${JSON.stringify(event)},{bubbles:true}));}`);
  const view = name => click(`.side-item[data-view="${name}"]`);
  const screenshot = async name => {const dir=process.env.KITCHEN_PASS_UI_SCREENSHOTS;if(!dir)return;await delay(300);await mkdir(dir,{recursive:true});const {data}=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(dir,`${name}.png`),Buffer.from(data,'base64'));};
  await waitText('#rowT3','43210'); await waitText('#overviewTopics',fixture);
  assert.equal(await evaluate('document.querySelector("#overviewTopics .t b")'),null);
  await screenshot('01-overview');
  // 独立展示真实编辑器，逐个验证鼠标和键盘说明，不访问 T3。
  await evaluate("$('processing').showModal()");
  for (const [key,meaning] of Object.entries({message:'自动追加',sender:'发送者 ID',group:'群名称',topic:'话题的标题',history:'不含当前提问',time:'本机时区'})) {
    const button = `document.querySelector('[data-var="${key}"]')`;
    const tip = `document.getElementById(${button}.getAttribute('aria-describedby'))`;
    const point = await evaluate(`(()=>{const b=${button};b.scrollIntoView({block:'center'});const r=b.getBoundingClientRect();return {x:r.x+5,y:r.y+5}})()`);
    await send('Input.dispatchMouseEvent',{type:'mouseMoved',...point});
    await until(()=>evaluate(`${tip}.offsetHeight>0`),key+' 悬停说明');
    assert.ok(await evaluate(`${tip}.textContent.includes('${meaning}')`));
    await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:1,y:1});
    await evaluate(`${button}.focus()`);
    assert.ok(await evaluate(`${tip}.offsetHeight>0`));
    await evaluate(`${button}.click()`);
    assert.ok(await evaluate(`$('procPrompt').value.endsWith('{{${key}}}') && !${tip}.offsetHeight`));
  }
  await click('#procClose');
  await click('#feishuSwitch'); await waitText('#topListenTxt','已暂停');
  assert.deepEqual(requests.find(r=>r.path==='/api/listen').body,{listening:false});
  overview.feishu_connected=false;overview.listening=true;emit('status.changed');await waitText('#topListenTxt','未连接');
  await view('activity'); await click('#activityListWrap [data-toggle-topic]'); await waitText('#activityListWrap .msg-b',fixture);
  assert.equal(await evaluate('document.querySelector(".msg-b b")'),null);
  await click('[data-act-pause]'); await waitText('#toast','拒绝暂停'); assert.equal(topic.status,'escalated');
  rejectPause=false; await click('[data-act-pause]');await waitText('#activityListWrap','已暂停');
  // 重置只修改轮次。只有执行器报告的在途任务才显示处理中。
  await click('[data-act-reset]');await waitText('#activityListWrap','等待回复');
  assert.doesNotMatch(await txt('#activityListWrap'),/处理中|查证中/);
  assert.equal(topic.consecutive_bot_turns,0);
  topic.status='running';emit('topic.updated');await waitText('#activityListWrap','处理中');
  topic.status='t3_waiting';emit('topic.updated');await waitText('#activityListWrap','待 T3 确认');
  topic.status='active';emit('topic.updated');await waitText('#activityListWrap','等待回复');
  topic.topic_title='SSE 新标题';emit('topic.updated');await waitText('#activityListWrap','SSE 新标题');
  await screenshot('02-topics');
  await click('#topicViewSeg [data-tmode="table"]');await waitText('#activityTableWrap','SSE 新标题');
  await click('#activityTableWrap [data-sort="duration"]');
  assert.equal(await txt('#activityTableWrap tbody tr:first-child td:first-child'),'SSE 新标题成员甲');
  await setInput('#topicSearch','另一话题','input');await waitText('#activityTableWrap','另一话题');assert.ok(!(await txt('#activityTableWrap')).includes('SSE 新标题'));
  await view('feishu'); await waitText('#dispAppId','cli_test');await click('#editFeishuBtn');
  assert.equal(await evaluate('document.getElementById("fmSecret").value'),'');
  // 模拟不支持新窗口的 WebView，避免测试真的访问飞书。
  await evaluate(`document.addEventListener('click',e=>{if(e.target.closest('a'))e.preventDefault()},{once:true})`);
  await click('a[href="https://open.feishu.cn/app"]');
  await until(()=>requests.some(r=>r.path==='/api/app/open'),'请求系统浏览器');
  assert.deepEqual(requests.find(r=>r.path==='/api/app/open')?.body,{target:'feishu'});
  // 在隔离页面拦截新窗口，验证弹窗失败提示及再次点击时的目标。
  await evaluate('window.savedOpen=window.open;window.open=()=>null');
  await click('#updateRelease');
  await waitText('#toast','允许此站点打开弹窗');
  await evaluate('window.open=()=>({location:{replace:url=>window.testRelease=url}})');
  await click('#updateRelease');
  await until(()=>evaluate('!!window.testRelease'),'重试发布页面');
  assert.equal(await evaluate('window.testRelease'),'https://github.com/liuzhiyong-alt/kitchen-pass/releases/latest');
  await evaluate('window.open=window.savedOpen');
  await setInput('#fmSecret','test-only-secret');await click('#fmSaveBtn');await waitText('#toast','操作失败');assert.ok(!(await txt('#toast')).includes('test-only-secret'));
  rejectSecret=false;await click('#fmSaveBtn');await waitText('#toast','凭证已保存');assert.equal(await evaluate('document.getElementById("fmSecret").value'),'');
  await click('#groupList [data-gsw]');await until(async()=>await evaluate('document.querySelector("[data-gsw]").getAttribute("aria-checked")')==='false','群白名单保存');
  await click('#addMemberBtn');await setInput('#mmName','新成员');await setInput('#mmAlias','a / b');await click('#mmSaveBtn');await waitText('#teamTableWrap','新成员');
  await screenshot('03-feishu');
  await view('mcp');await waitText('#mcpTools','read_thread');
  mcp.logs.push({client_name:'local',tool_name:'read_thread',summary:fixture,status_code:200,duration_ms:42,created_at:1700000000});emit('mcp.called');await waitText('#mcpLogs',fixture);
  await setInput('#mcpPort','19100');await waitText('#toast','MCP 端口已更新');assert.equal(mcp.port,19100);await screenshot('04-mcp');
  await view('settings');await click('#settingsSubNav [data-set-tab="guard"]');await click('#maxTurnsSeg [data-turns="6"]');await until(async()=>await evaluate('document.querySelector("#maxTurnsSeg button.on").dataset.turns')==='6','护栏保存');assert.equal(settings.guard.max_bot_turns,6);
  await click('#settingsSubNav [data-set-tab="general"]');await click('#themeSeg [data-th="dark"]');await until(async()=>await evaluate('document.documentElement.dataset.theme')==='dark','主题保存');
  await click('#swNotify'); await until(async()=>settings.ui.notifications===true,'桌面通知偏好保存');
  await click('#settingsSubNav [data-set-tab="update"]');
  await click('#updateCheck');await waitText('#updateState','发现新版本');await waitText('#updateVersion','1.1.0');
  update.status='downloading';update.progress=42;emit('update.changed');await waitText('#updateState','42%');
  update.status='ready';emit('update.changed');await waitText('#updateState','等待安装');
  await screenshot('05-settings'); await click('#updateDismiss');await until(async()=>await evaluate('document.getElementById("updatePill").hidden'),'隐藏更新提醒');
  await click('#trayBtn');await click('#trayQuit');await waitText('#quitDetails','SSE 新标题');
  assert.equal(cdp.errors.length,0,JSON.stringify(cdp.errors));
  assert.ok(clients.size>0,'SSE 保持连接');
});

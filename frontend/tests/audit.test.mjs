// 使用 Node 24 与本机 Chromium 的 CDP，启动纯本地 API/SSE 测试服务，不访问飞书或 T3。
// 运行：node --test frontend/tests/audit.test.mjs；此文件仅证明本地契约及浏览器行为。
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
// 独立保存契约服务收到的配置，重新打开时只返回已经确认的写入。
let savedProcessing, rejectProcessing;
const assetDir = process.env.KITCHEN_PASS_AUDIT_ASSETS;
const fixture = '<b>外部文字</b>';
const topic = {feishu_thread_id:'topic/test',chat_id:'chat1',chat_name:'测试群',root_message_id:'om_test',topic_title:fixture,participants_summary:'成员甲',t3_thread_id:'local1',consecutive_bot_turns:4,last_duration_ms:1200,status:'escalated',updated_at:1700000000};
const other = {...topic,feishu_thread_id:'topic2',topic_title:'另一话题',consecutive_bot_turns:1,status:'done',last_duration_ms:400};
const member = {id:'member1',name:'成员甲',aliases:['甲'],bot_name:'甲-AI',bot_open_id:'ou_bot',user_open_id:'ou_user'};
const groups = [{id:'chat1',name:'测试群',enabled:true}];
const team = [member,{...member,id:'member2',name:'成员乙'}].map(m=>({...m,bot_open_id:'ou_'+ 'a'.repeat(32),user_open_id:'ou_'+ 'b'.repeat(32)}));
const overview = {mode:'full',listening:true,feishu_connected:true,t3_ready:true,t3_port:43210,mcp_url:'http://127.0.0.1:18900/mcp',topics_today:2,average_duration_ms:800,noise_count:3,escalated:1,active:0};
const settings = {mode:'full',listening:true,runner:{type:'t3',t3_port:0,t3_origin:''},guard:{max_bot_turns:4,timeout_seconds:300,system_prompt:'只读'},ui:{theme:'light',navigation:'side',auto_start:true,reduce_motion:false,check_before_quit:true},update:{auto_check:true,auto_download:true,auto_restart:false,mirror_prefix:'',custom_feed_url:''}};
const feishu = {app_id:'cli_test',has_secret:true,bot_name:'本机机器人',bot_open_id:'ou_self',allowed_groups:groups,colleagues:team};
const mcp = {bind:'127.0.0.1',port:18900,url:overview.mcp_url,tools:[{name:'read_thread',description:'读取话题'}],logs:[]};
const update = {current_version:'1.0.0',new_version:'',status:'latest',progress:0};
const requests = [];
const clients = new Set();
let failGet = '';
let runtimeMode='approval-required';
let failModels = false;
let slowWrite = false;
let slowFeishu = false;

let rejectPause = true;
let rejectSecret = false;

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
    try {res.writeHead(200,{'Content-Type':types[file.split('.').pop()]});res.end(await readFile(assetDir ? join(assetDir,file) : new URL(file,assets)));} catch {res.end();} return;
  }
  requests.push({path,method:req.method,body});
  if(path==='/api/app/open')return json({opened:true});
  if(path==='/api/processing'){
    if(req.method==='PUT'){
      if(rejectProcessing)return json({error:'会话或权限已变更'},409);
      savedProcessing=body.processing;
      return json({ok:true});
    }
    return json({t3_saved:true,processing:savedProcessing,prompt:''});
  }
  if(path==='/api/credentials/clear')return json({ok:true});
  if(path==='/api/processing/test')return json({content:'本机测试结果'});
  if(path==='/api/t3/catalog'){
    const query=new URL(req.url,'http://localhost').searchParams;
    if(query.get('part')==='models')return failModels?json({error:'timeout'},503):json({models:[{id:'m',provider:'test',name:'Model'}]});
    if(query.get('project')==='old')return json({error:'missing'},409);
    return json({projects:[{id:'p',name:'项目'},{id:'old',name:'归档'},...Array.from({length:8},(_,i)=>({id:'p'+i,name:'项目'+i}))],
      threads:[{id:'main',runtime_mode:runtimeMode},...Array.from({length:8},(_,i)=>({id:'t'+i,name:'会话'+i,runtime_mode:'approval-required'}))],worktrees:[]});
  }
  const data = {'/api/overview':overview,'/api/topics':[topic,other],'/api/feishu':feishu,'/api/settings':settings,'/api/mcp/status':mcp,'/api/update/status':update,'/api/topics/topic%2Ftest/messages':[{role:'peer-human',sender_name:'成员甲',content:fixture,created_at:1700000000}]};
  if (req.method === 'GET' && path === '/api/feishu' && slowFeishu) await delay(500);
  if (req.method === 'GET' && path === failGet) return json({error:'测试读取失败'},503);
  if (req.method === 'GET' && data[path]) return json(data[path]);
  if (path === '/api/listen') {Object.assign(overview,body);Object.assign(settings,body);return json({});}
  if (path === '/api/topics/topic%2Ftest/reset-turns') {topic.consecutive_bot_turns=0;topic.status='active';return json({});}
  if (path === '/api/topics/topic%2Ftest/pause') {if(rejectPause)return json({error:'拒绝暂停'},400);topic.status='paused';return json({});}
  if (path === '/api/settings' && req.method === 'PUT') {if(slowWrite) await delay(600);for(const [key,patch] of Object.entries(body)) Object.assign(settings[key],patch);return json({});}
  if (path === '/api/feishu/credentials') {if(rejectSecret)return json({error:body.app_secret},400);feishu.app_id=body.app_id;feishu.bot_name=body.bot_name;return json({});}
  if (path === '/api/feishu/trust') {
    feishu.trusted=body.enabled?[{app:feishu.app_id,chat:body.chat,peer:body.peer}]:[];
    return json({});
  }
  if (path === '/api/feishu/groups/chat1') {groups[0].enabled=body.enabled;return json({});}
  if (path.startsWith('/api/feishu/team/') && req.method==='DELETE') {feishu.colleagues=feishu.colleagues.filter(m=>m.id!==path.split('/').at(-1));return json({});}
  if (path === '/api/feishu/team/import') {feishu.colleagues=body.colleagues;feishu.allowed_groups=body.allowed_groups;return json({});}
  if (path === '/api/feishu/test') return json({error:'离线测试禁止外部连接'},503);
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
  return [process.env.CHROMIUM_PATH,'C:/Program Files/Google/Chrome/Application/chrome.exe','C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe','/Applications/Google Chrome.app/Contents/MacOS/Google Chrome','/usr/bin/chromium','/usr/bin/google-chrome'].find(p => p && existsSync(p));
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

test('UI 审计：本地契约浏览器回归', {timeout:180000}, async t => {
  const binary = chromiumPath(); assert.ok(binary,'请指定 CHROMIUM_PATH');
  const server = createServer((req,res)=>serve(req,res).catch(e=>{res.writeHead(500);res.end(String(e));}));
  await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
  const profile = await mkdtemp(join(tmpdir(),'kp-ui-'));
  const proc = spawn(binary,['--headless','--disable-background-networking','--disable-component-update','--no-proxy-server','--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1','--disable-gpu','--no-first-run','--no-default-browser-check','--remote-debugging-port=0',`--user-data-dir=${profile}`,'about:blank'],{stdio:'ignore'});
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
  const click = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const txt = selector => evaluate(`document.querySelector(${JSON.stringify(selector)})?.textContent || ''`);
  const waitText = (selector,text) => until(async()=> (await txt(selector)).includes(text),`${selector} 包含 ${text}`);
  const setInput = (selector,val,event='change') => evaluate(`{const el=document.querySelector(${JSON.stringify(selector)});el.value=${JSON.stringify(val)};el.dispatchEvent(new Event(${JSON.stringify(event)},{bubbles:true}));}`);
  const view = name => click(`.side-item[data-view="${name}"]`);
  const screenshot = async name => {const dir=process.env.KITCHEN_PASS_UI_SCREENSHOTS;if(!dir)return;await delay(300);await mkdir(dir,{recursive:true});const {data}=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(dir,`${name}.png`),Buffer.from(data,'base64'));};
  // 每个审计项重新载入页面，避免一个失败阻止后续断言。
  const visible = selector => evaluate(`((e)=>!!e && !!e.getClientRects().length && getComputedStyle(e).visibility!=='hidden')(document.querySelector(${JSON.stringify(selector)}))`);
  const key = async (key, code=key) => {
    const vk={Enter:13,Tab:9,Escape:27,ArrowDown:40,ArrowUp:38}[key];
    const params={key,code,...(vk?{windowsVirtualKeyCode:vk,nativeVirtualKeyCode:vk}:{})};
    await send('Input.dispatchKeyEvent',{type:'keyDown',...params,...(key==='Enter'?{text:'\r',unmodifiedText:'\r'}:{})});await send('Input.dispatchKeyEvent',{type:'keyUp',...params});
  };
  const pointer = async selector => {
    const rect=await evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(selector)});e.scrollIntoView({block:'nearest'});const r=e.getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2}})()`);
    for(const type of ['mousePressed','mouseReleased']) await send('Input.dispatchMouseEvent',{type,...rect,button:'left',clickCount:1});
  };
  const panels = () => evaluate('[...document.querySelectorAll(".set-panel:not([hidden])")].map(e=>e.dataset.panel)');
  const cur = selector => evaluate(`document.querySelector(${JSON.stringify(selector)}) ? {...document.querySelector(${JSON.stringify(selector)}).dataset} : null`);
  const reset = async () => {
    savedProcessing={enabled:false,strategy:'continue',thread_id:'main',project_id:'p',runtime_mode:'approval-required'};
    rejectProcessing=false;
    failGet=''; slowFeishu=false; feishu.app_id='cli_test';feishu.has_secret=true;feishu.colleagues=team;feishu.allowed_groups=groups;
    overview.feishu_connected=true;overview.approvals=[];settings.ui.navigation='side';settings.ui.theme='light';settings.ui.reduce_motion=true;
    Object.assign(update,{status:'found',error:'',new_version:'1.1.0',hidden:false});
    await send('Emulation.setDeviceMetricsOverride',{width:900,height:680,deviceScaleFactor:1,mobile:false});
    // 每个场景以新安装状态开始。单个场景内重新加载仍应保留上次页面。
    await send('Storage.clearDataForOrigin',{origin:`http://127.0.0.1:${server.address().port}`,storageTypes:'local_storage'});
    await send('Page.navigate',{url:`http://127.0.0.1:${server.address().port}/?case=${Date.now()}`});await waitText('#overviewTopics',fixture);await waitText('#dispAppId','cli_test');await waitText('#updateVersion','1.1.0');
  };
  const issue = async (name,fn) => t.test(name,async()=>{try{await reset();await fn();}catch(e){console.error(name,e.message);throw e;}});
  await issue('指定群的机器人信任可授予并撤销',async()=>{
    feishu.colleagues=[member];
    emit('status.changed');
    await view('feishu');
    await until(async()=>!!(await cur('[data-trust="ou_bot"]')),'加载机器人');
    for (const enabled of [true,false]) {
      await click('#groupList summary');
      assert.match(await txt('#groupList summary'),/机器人自动讨论/);
      assert.match(await txt('[data-trust="ou_bot"]'),enabled?/允许自动讨论/:/撤销自动讨论/);
      await click('[data-trust="ou_bot"]');
      await waitText('#groupList',enabled?'已允许 1 个':'已允许 0 个');
      const request=requests.filter(r=>r.path==='/api/feishu/trust').at(-1);
      assert.equal(request.method,'PUT');
      assert.deepEqual(request.body,{chat:'chat1',peer:'ou_bot',enabled});
    }
  });
  await issue('消息处理入口和群搜索不影响已保存的群',async()=>{
    await view('feishu');
    assert.ok(await visible('[data-action="processing"]'));
    await setInput('#groupSearch','no-group','input');
    await waitText('#groupList','没有匹配');
    await setInput('#groupSearch','chat1','input');
    await waitText('#groupList','测试群');
    assert.ok(groups[0].enabled);
    await send('Page.reload');
    await waitText('#dispAppId','cli_test');
    assert.ok(await visible('#view-feishu'));
  });
  await issue('审批按截止时间禁用且展示完整原文',async()=>{
    overview.approvals=[{id:'elapsed',target:'测试群',content:fixture,title:'待发标题',mentions:['成员甲'],expires_at:1}];
    emit('approval.changed');
    await waitText('#approvalList','已过期');
    assert.match(await txt('#approvalList'),/待发标题.*成员甲/s);
    assert.ok(await evaluate('document.querySelector("[data-approval]").disabled'));
    assert.equal(await txt('#approvalList .msg-b'),fixture);
  });
  await issue('重审展示真实期限，送达未知不提供重发按钮',async()=>{
    overview.approval_results=[
      {id:'draft',status:'expired',retryable:true,retry_until_ms:Date.now()+60000},
      {id:'old',status:'expired',retryable:true,retry_until_ms:1},
      {id:'unknown',status:'unknown',retryable:false}
    ];
    emit('approval.changed');
    await waitText('#approvalList','重审剩余');
    assert.match(await txt('#approvalList'),/审批已过期，未发送.*重审已截止.*核对飞书原话题/s);
    assert.deepEqual(await evaluate('[...document.querySelectorAll("#approvalList [data-retry]")].map(b=>[b.dataset.approval,b.disabled])'),[['draft',false],['old',true]]);
    overview.approval_results=[];
    emit('approval.changed');
  });
  await issue('仅支持追问的草稿展示连续讨论，已授权话题可随时停止',async()=>{
    overview.approvals=[{id:'ask',discussion_peer:'对端',content:'【追问】依据是什么？'},{id:'normal',content:'普通消息'}];
    overview.discussions=[{id:'grant',peer:'对端',title:'收件调查',remaining:2,until_ms:Date.now()+60000}];
    emit('approval.changed');
    await waitText('#approvalList','本话题连续讨论');
    assert.deepEqual(await evaluate('[...document.querySelectorAll("[data-discussion]")].map(b=>b.dataset.approval)'),['ask']);
    assert.equal(await txt('[data-stop-discussion]'),'停止自动回复');
    overview.discussions=[];overview.approvals=[];emit('approval.changed');
  });
  await issue('UI-01 更新错误持续显示及重试',async()=>{
    await view('settings');await click('[data-set-tab="update"]');update.status='installed';emit('update.changed');await waitText('#updateState','已安装');
    update.check_error='网络不可用';emit('update.changed');await waitText('#updateState','网络不可用');
    assert.match(await txt('#updateState'),/已安装.*检查更新失败/);
    assert.equal(await visible('#updatePill'),false);
    assert.equal(await txt('#updateCheck'),'重试检查');
    delete update.check_error;
    Object.assign(update,{status:'error',error:'离线样本校验失败'});emit('update.changed');await waitText('#updateState','离线样本校验失败');assert.match(await txt('#updateState'),/^更新失败 · 离线样本校验失败$/);assert.equal(await visible('#updatePill'),true);assert.equal(await evaluate('document.querySelector("#updateCheck").disabled'),false);
  });
  await issue('UI-01 自动更新 12 态与操作按钮矩阵（无真实安装）',async()=>{
    await view('settings');await click('[data-set-tab="update"]');update.url='https://example.invalid/release';
    const cases={source:'开发构建',idle:'等待检查',checking:'正在检查',latest:'已是最新版本',found:'发现新版本',downloading:'下载中',ready:'等待安装',waiting:'等待任务完成',available:'可手动更新',applying:'正在安装',installed:'已安装',error:'更新失败'};
    for(const [status,label] of Object.entries(cases)){Object.assign(update,{status,error:status==='error'?'离线样本失败':'',progress:42});emit('update.changed');await waitText('#updateState',label);assert.equal(await visible('#updateDownload'),status==='found');assert.equal(await visible('#updateApply'),status==='ready');assert.equal(await visible('#updateRelease'),status==='available');}
    await screenshot('audit-update-error');
  });
  await issue('UI-03 删除必须可在网页确认且拒绝不写入（非原生实测）',async()=>{
    await view('feishu');
    // 原生 JS confirm 属于旧行为：拒绝它，防止测试悬挂，但不能当作网页确认通过。
    const result=await evaluate(`(()=>{const orig=window.confirm;window.confirm=()=>false;document.querySelector('#teamTableWrap [data-delete-member]').click();window.confirm=orig;return true})()`);assert.equal(result,true);
    assert.ok(await evaluate('[...document.querySelectorAll("[role=dialog]")].some(e=>e.getClientRects().length && /删除/.test(e.textContent))'),'应展示可访问的删除确认');assert.equal(requests.filter(r=>r.method==='DELETE').length,0);await key('Escape');await until(async()=>!(await visible('#confirmModal')),'取消删除');assert.equal(requests.filter(r=>r.method==='DELETE').length,0);await click('#teamTableWrap [data-delete-member]');await click('#confirmAction');await until(()=>requests.some(r=>r.method==='DELETE'),'确认删除才发送');await until(async()=>!(await txt('#teamTableWrap')).includes('成员甲'),'删除后成员消失');
  });
  await issue('UI-04 全部话题重置搜索、筛选和导航',async()=>{
    await view('activity');await click('[data-sub-filter="done"]');await click('#groupFilterField');await click('#popList [data-val="chat1"]');await setInput('#topicSearch','另一话题','input');await view('overview');await click('#view-overview [data-jump="activity"]');
    assert.match(await txt('#activityListWrap'),/外部文字/);assert.match(await txt('#activityListWrap'),/另一话题/);assert.equal(await evaluate('document.querySelector("#topicSearch").value'),'');assert.equal(await txt('#groupFilterVal'),'全部群组');assert.equal((await cur('#activitySubNav .cur')).subFilter,'all');
  });
  await issue('UI-05 导入覆盖前有确认，未确认无写请求',async()=>{
    await view('feishu');const count=requests.filter(r=>r.path==='/api/feishu/team/import').length;
    await evaluate(`(()=>{const d=new DataTransfer();d.items.add(new File([JSON.stringify({allowed_groups:[],colleagues:[]})],'team.json',{type:'application/json'}));const i=document.querySelector('#teamImportFile');i.files=d.files;i.dispatchEvent(new Event('change',{bubbles:true}));})()`);await delay(500);
    assert.equal(requests.filter(r=>r.path==='/api/feishu/team/import').length,count,'确认前不可整体覆盖');assert.ok(await evaluate('[...document.querySelectorAll("[role=dialog]")].some(e=>e.getClientRects().length && /导入/.test(e.textContent))'));await key('Escape');await until(async()=>!(await visible('#confirmModal')),'取消覆盖');assert.equal(requests.filter(r=>r.path==='/api/feishu/team/import').length,count);
  });
  await issue('UI-05 确认后的慢速预检仍可取消，不执行旧授权',async()=>{
    await view('feishu');const count=requests.filter(r=>r.path==='/api/feishu/team/import').length;
    await evaluate(`(()=>{const d=new DataTransfer();d.items.add(new File([JSON.stringify({allowed_groups:[],colleagues:[]})],'team.json'));const i=document.querySelector('#teamImportFile');i.files=d.files;i.dispatchEvent(new Event('change',{bubbles:true}));})()`);
    await until(()=>visible('#confirmModal'),'导入预览');slowFeishu=true;const reads=requests.filter(r=>r.path==='/api/feishu'&&r.method==='GET').length;
    try {await click('#confirmAction');await until(()=>requests.filter(r=>r.path==='/api/feishu'&&r.method==='GET').length>reads,'确认预检已开始');await key('Escape');await until(async()=>!(await visible('#confirmModal')),'预检中取消');await delay(700);assert.equal(requests.filter(r=>r.path==='/api/feishu/team/import').length,count,'取消旧授权后不得覆盖');}finally{slowFeishu=false;}
  });
  await issue('UI-05 预览后团队配置变更时拒绝覆盖',async()=>{
    await view('feishu');const count=requests.filter(r=>r.path==='/api/feishu/team/import').length;
    await evaluate(`(()=>{const d=new DataTransfer();d.items.add(new File([JSON.stringify({allowed_groups:[],colleagues:[]})],'team.json'));const i=document.querySelector('#teamImportFile');i.files=d.files;i.dispatchEvent(new Event('change',{bubbles:true}));})()`);await until(()=>visible('#confirmModal'),'导入预览');
    feishu.colleagues=[...team,{id:'external',name:'其他配置变更'}];await click('#confirmAction');await waitText('#toast','重新导入预览');assert.equal(requests.filter(r=>r.path==='/api/feishu/team/import').length,count);
  });
  await issue('UI-06 隐藏侧栏、折叠菜单不可进入键盘焦点',async()=>{
    await view('activity');await click('#sideActivityBtn');assert.equal(await evaluate('document.querySelector("#activitySubWrap").inert'),true);await evaluate('document.querySelector("#activitySubNav button").focus()');assert.equal(await evaluate('document.querySelector("#activitySubWrap").contains(document.activeElement)'),false);
    await click('#sideToggleA');await until(()=>evaluate('!document.body.classList.contains("side-nav")'),'顶部导航');assert.equal(await evaluate('document.querySelector("#sidebar").inert'),true);await evaluate('document.querySelector("#sideToggleB").focus()');
    for(let i=0;i<18;i++){await key('Tab');assert.equal(await evaluate('document.querySelector("#sidebar").contains(document.activeElement)'),false);}
  });
  await issue('UI-06 弹窗焦点进入、Tab 约束、关闭恢复',async()=>{
    await view('feishu');await pointer('#editFeishuBtn');await until(()=>visible('#feishuModal'),'凭证弹窗');await delay(200);
    for(let i=0;i<12;i++){assert.ok(await evaluate('document.querySelector("#feishuModal").contains(document.activeElement)'),'焦点不得落在背景');await key('Tab');}
    await key('Escape');await until(async()=>!(await visible('#feishuModal')),'Escape 关闭');assert.equal(await evaluate('document.activeElement.id'),'editFeishuBtn');
  });
  await issue('UI-06 话题行可键盘访问',async()=>{await view('activity');assert.ok(await evaluate('document.querySelector("#activityListWrap [data-toggle-topic]").tabIndex>=0'));await evaluate('document.querySelector("#activityListWrap [data-toggle-topic]").focus()');await key('Enter');await until(()=>visible('#activityListWrap .topic-expand'),'键盘打开话题详情');});
  await issue('UI-06 菜单支持键盘选择',async()=>{await pointer('#modeField');await until(()=>visible('#popover'),'模式菜单');await delay(100);assert.ok(await evaluate('document.querySelector("#popover").contains(document.activeElement)'));await key('ArrowDown');await key('Enter');await until(()=>requests.some(r=>r.path==='/api/listen'&&r.body?.mode==='mcp-only'),'键盘选择仅 MCP');overview.mode='full';settings.mode='full';});
  await issue('UI-07 总览话题跳转同步全部导航',async()=>{await view('activity');await click('[data-sub-filter="done"]');await view('overview');await click('#overviewTopics [data-toggle-topic]');assert.equal((await cur('#activitySubNav .cur')).subFilter,'all');assert.ok(await visible('#activityListWrap .topic-expand'));});
  await issue('UI-08 设置重入及更新胶囊同步导航',async()=>{await view('settings');await click('[data-set-tab="update"]');await view('overview');await view('settings');const selected=(await cur('#settingsSubNav .cur'))?.setTab;const displayed=await panels();assert.ok((selected && displayed.length===1 && displayed[0]===selected)||(!selected&&displayed.length===4),JSON.stringify({selected,displayed}));await click('#updatePill');assert.deepEqual(await panels(),['update']);assert.equal((await cur('#settingsSubNav .cur')).setTab,'update');});
  for(const theme of ['light','dark']) await issue(`UI-09 800×540 顶栏 ${theme} 更新胶囊不遮挡导航`,async()=>{
    settings.ui.navigation='top';settings.ui.theme=theme;overview.approvals=[{id:'min',target:'测试群',content:'离线审批'}];update.status='ready';await send('Emulation.setUserAgentOverride',{userAgent:await evaluate('navigator.userAgent'),platform:'MacIntel'});await send('Page.reload');await waitText('#updateVersion','1.1.0');await waitText('#approvalList','离线审批');await send('Emulation.setDeviceMetricsOverride',{width:800,height:540,deviceScaleFactor:1,mobile:false});await delay(300);await screenshot(`audit-min-${theme}`);
    const obscured=await evaluate(`(()=>[...document.querySelectorAll('#segNav button,.top-actions button')].filter(b=>b.getClientRects().length).filter(b=>{const r=b.getBoundingClientRect();const hit=document.elementFromPoint(r.x+r.width/2,r.y+r.height/2);return !b.contains(hit)}).map(b=>b.id||b.textContent))()`);assert.deepEqual(obscured,[]);
  });
  await issue('UI-10 最小窗口长 ID 不挤压姓名和操作列，完整 ID 可查看',async()=>{await view('feishu');await send('Emulation.setDeviceMetricsOverride',{width:800,height:540,deviceScaleFactor:1,mobile:false});await delay(200);const geometry=await evaluate(`(()=>{const wrap=document.querySelector('#teamTableWrap');const name=wrap.querySelector('tbody td b').getBoundingClientRect();const last=wrap.querySelector('tbody td:last-child').getBoundingClientRect();const code=wrap.querySelector('tbody td:nth-child(3) code');return {nameWidth:name.width,right:last.right,wrapRight:wrap.getBoundingClientRect().right,title:code.title,id:code.textContent}})()`);assert.ok(geometry.nameWidth>=35&&geometry.right<=geometry.wrapRight+2,JSON.stringify(geometry));assert.equal(geometry.title,geometry.id);await screenshot('audit-team-long-id');});
  await issue('UI-11 焦点中的非法端口有恢复或明确非法标识',async()=>{await view('mcp');await evaluate('document.querySelector("#mcpPort").focus()');await setInput('#mcpPort','65536');await waitText('#toast','65535');assert.ok(await evaluate(`(()=>{const i=document.querySelector('#mcpPort');return i.value==='18900'||i.getAttribute('aria-invalid')==='true'})()`));assert.equal(mcp.port,18900);});
  await issue('UI-12 未配置飞书有就地配置入口',async()=>{feishu.has_secret=false;overview.feishu_connected=false;emit('status.changed');await waitText('#credentialStatus','未配置');assert.ok(await evaluate('[...document.querySelectorAll("#rowFeishu button")].some(b=>/配置|凭证/.test(b.textContent))'));});
  await issue('外链仅请求打开飞书开放平台',async()=>{
    await view('feishu');await click('#editFeishuBtn');await click('#feishuPlatform');
    await until(()=>requests.some(r=>r.path==='/api/app/open'&&r.body.target==='feishu'),'打开系统浏览器');
  });
  await issue('四种策略在候选较多时也只显示单个下拉框',async()=>{
    await view('feishu');await click('[data-action="processing"]');
    await waitText('#procAccess','Supervised');
    for(const mode of ['continue','fresh','topic','new']){
      await setInput('#procMode',mode);
      const fixed=['continue','fresh'].includes(mode);
      assert.equal(await evaluate('document.querySelectorAll("#processing input[type=search]").length'),0);
      assert.equal(await visible('#procThread'),fixed);
      assert.ok(await visible('#procProject'));
      assert.equal(await evaluate('document.querySelector("#procModel").disabled'),fixed);
      assert.equal(await evaluate('document.querySelector("#procWorkspace").disabled'),fixed);
      assert.ok(await evaluate('document.querySelector("#procProject").options.length>6'));
      if(fixed){
        await setInput('#procThread','t7');
        assert.equal(await evaluate('document.querySelector("#procThread").value'),'t7');
      }
    }
    await click('#procClose');
  });
  // 模拟缺少 JS 原生确认框的 WebView，实际点击页面并检查请求和回读结果。
  await issue('自动处理必须确认，保存失败保留草稿，成功后关闭并回显',async()=>{
    await view('feishu');await click('[data-action="processing"]');
    await waitText('#procAccess','Supervised');
    await evaluate('window.confirm=()=>false');
    const start=requests.length;
    await click('#procEnable');await click('#procSave');
    assert.ok(await visible('#procConfirm'));
    assert.match(await txt('#procConfirm'),/Supervised/);
    assert.match(await txt('#procConfirm'),/直接发回原话题/);
    assert.equal(await evaluate('document.activeElement.id'),'procReject');
    await key('Escape');
    await until(async()=>!(await visible('#procConfirm')),'取消保存');
    assert.ok(await visible('#processing'));
    assert.ok(!requests.slice(start).some(r=>r.method==='PUT'));
    rejectProcessing=true;
    await click('#procSave');await pointer('#procAccept');
    await waitText('#procNotice','会话或权限已变更');
    assert.ok(await evaluate('document.querySelector("#procEnable").checked'));
    rejectProcessing=false;
    await click('#procSave');await pointer('#procAccept');
    await until(async()=>!(await visible('#processing')),'确认保存后关闭');
    const writes=requests.slice(start).filter(r=>r.path==='/api/processing'&&r.method==='PUT');
    assert.equal(writes.length,2);
    assert.ok(writes[1].body.confirmed && writes[1].body.processing.enabled);
    await click('[data-action="processing"]');await until(()=>visible('#processing'),'重新打开');
    assert.ok(await evaluate('document.querySelector("#procEnable").checked'));
    await click('#procClose');
  });
  // 测试与清理共用确认交互，取消不得产生外部副作用。
  await issue('本机测试和凭证清理各自确认，取消不发请求',async()=>{
    await view('feishu');await click('[data-action="processing"]');
    await waitText('#procAccess','Supervised');
    await evaluate('window.confirm=()=>false');
    await click('#procTry summary');await setInput('#procMessage','测试');
    await click('#procRun');await click('#procAccept');
    await waitText('#procPreview','本机测试结果');
    await click('#procAuth summary');await click('#procCleanup summary');
    const start=requests.length;
    for(const button of ['#procForget','#procClearCredentials']){
      await click(button);assert.ok(await visible('#procConfirm'));
      await click('#procReject');await until(async()=>!(await visible('#procConfirm')),'取消清理');
    }
    assert.ok(!requests.slice(start).some(r=>r.path==='/api/credentials/clear'));
    await click('#procForget');await pointer('#procAccept');
    await until(async()=>!(await visible('#processing')),'断开本机连接后关闭');
    const clears=requests.slice(start).filter(r=>r.path==='/api/credentials/clear');
    assert.deepEqual(clears.map(r=>r.body),[{scope:'t3',confirmed:true}]);
  });
  await issue('主控改权后清除移交选择',async()=>{
    await view('feishu');await click('[data-action="processing"]');
    await waitText('#procAccess','Supervised');
    await click('#procHandoff');
    assert.ok(await evaluate('document.querySelector("#procHandoff").checked'));
    try{
      runtimeMode='full-access';
      await click('#procRefresh');await waitText('#procAccess','完全访问');
      assert.equal(await visible('#procHandoffRow'),false);
      assert.equal(await evaluate('document.querySelector("#procHandoff").checked'),false);
    }finally{runtimeMode='approval-required';}
    await click('#procClose');
  });
  await issue('项目、模型、移交开关与变量说明',async()=>{
    await view('feishu');await click('[data-action="processing"]');
    await waitText('#procAccess','Supervised');
    assert.ok(await visible('#procHandoffRow'));
    await click('#procHandoff');
    const select=(id,value)=>evaluate(`{const el=document.getElementById("${id}");el.value="${value}";el.dispatchEvent(new Event("change"))}`);
    await select('procMode','topic');
    assert.equal(await visible('#procHandoffRow'),false);
    await waitText('#procModel','Model');
    await evaluate('document.querySelector("#procModel").selectedIndex=1');
    failModels=true;
    try{
      await click('#procRefresh');await waitText('#procModelStatus','暂时');
      assert.equal(await evaluate('document.querySelector("#procModel").selectedIndex'),1);
      await select('procProject','old');await waitText('#procNotice','改选');
      await select('procProject','p');await waitText('#procNotice','更换目标');
      await waitText('#procStatus','已连接');
    }finally{failModels=false;}
    for(const key of ['message','sender','group','topic','history','time']){
      const pos=await evaluate(`(()=>{const el=document.querySelector('[data-var="${key}"]');el.scrollIntoView({block:"center"});const r=el.getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2}})()`);
      await send('Input.dispatchMouseEvent',{type:'mouseMoved',...pos});
      await until(()=>visible('#tip-'+key),'悬停说明 '+key);
      await send('Input.dispatchMouseEvent',{type:'mouseMoved',x:1,y:1});
      await evaluate(`document.querySelector('[data-var="${key}"]').focus()`);
      assert.ok(await visible('#tip-'+key),key);
      await click('[data-var="'+key+'"]');
    }
    assert.equal(await evaluate('document.querySelector("#procPrompt").value'),'{{message}}{{sender}}{{group}}{{topic}}{{history}}{{time}}');
    await click('#procClose');
  });
  await issue('UI-13 草稿测试流程明确，不连接真实飞书',async()=>{await view('feishu');await click('#editFeishuBtn');await setInput('#fmAppId','cli_draft');await setInput('#fmSecret','fixture-secret');const n=requests.filter(r=>r.path==='/api/feishu/test').length;await click('#fmTestBtn');await delay(300);assert.equal(requests.filter(r=>r.path==='/api/feishu/test').length,n,'未保存草稿不得测试已保存凭证');assert.match(await txt('#fmTestHint'),/先保存/);});
  await issue('UI-14 更换应用必须输入新密钥，保存不影响提示词',async()=>{
    await view('feishu');await click('#editFeishuBtn');await setInput('#fmAppId','cli_changed');
    const n=requests.length;
    await click('#fmSaveBtn');await waitText('#fmTestHint','App Secret');
    assert.equal(requests.slice(n).some(r=>r.path==='/api/feishu/credentials'),false);
    await setInput('#fmSecret','new-test-secret');await click('#fmReveal');
    assert.equal(await evaluate('document.querySelector("#fmSecret").type'),'text');
    await click('#fmSaveTest');await until(()=>feishu.app_id==='cli_changed','凭证写入');
    await until(()=>requests.slice(n).some(r=>r.path==='/api/feishu/test'),'保存后测试');
    await waitText('#fmTestHint','凭证已保存，但连接测试失败');
    assert.equal(requests.slice(n).some(r=>r.path==='/api/settings' && r.method==='PUT'),false);
    assert.equal(await evaluate('document.querySelector("#fmSecret").value'),'');
  });
  await issue('UI-15 初始资源读取失败持久呈现',async()=>{failGet='/api/topics';await send('Page.reload');await waitText('#dispAppId','cli_test');await delay(2400);await view('activity');assert.ok(await evaluate('[...document.querySelectorAll("[role=status],#view-activity")].some(e=>e.getClientRects().length && !e.closest("#toast") && /读取失败|加载失败|无法读取|重试/.test(e.textContent))')); });
  await issue('UI-15 陈旧凭证禁止保存，SSE 重连后重新读取',async()=>{
    await view('feishu');await click('#editFeishuBtn');await until(()=>visible('#feishuModal'),'凭证编辑');await setInput('#fmAppId','cli_draft');failGet='/api/feishu';emit('status.changed');await waitText('#resourceStatus','显示旧数据');
    const n=requests.filter(r=>r.path==='/api/feishu/credentials').length;await click('#fmSaveBtn');assert.equal(requests.filter(r=>r.path==='/api/feishu/credentials').length,n);await waitText('#fmTestHint','刷新');await key('Escape');await click('#editFeishuBtn');assert.equal(await visible('#feishuModal'),false);
    failGet='';for(const res of clients)res.end();await waitText('#resourceStatus','正在重连');await until(async()=>!(await visible('#resourceStatus')),'SSE 重连及所有资源恢复');await click('#editFeishuBtn');await until(()=>visible('#feishuModal'),'恢复后可以编辑');
  });
  await issue('UI-16 非总览审批事件有持续入口',async()=>{await view('mcp');overview.approvals=[{id:'fixture',target:'测试群',content:'离线审批样本'}];emit('approval.changed');await waitText('#approvalList','离线审批样本');await delay(2400);assert.ok(await evaluate('[...document.querySelectorAll("button,a,[role=status]")].some(e=>e.getClientRects().length && !e.closest("#toast") && /待确认|发送确认|审批/.test(e.textContent))'));});
  await issue('UI-17 待拍板展开有主行动提示，表格查看定位并展开',async()=>{await view('activity');await click('#activityListWrap [data-toggle-topic]');await until(()=>visible('[data-copy-topic]'),'话题操作');assert.match(await txt('[data-copy-topic]'),/复制待拍板话题/);assert.equal(await evaluate('document.querySelector("[data-copy-topic]").dataset.copyTopic'),topic.topic_title);assert.equal(await visible('[data-act-feishu]'),false);await click('#topicViewSeg [data-tmode="table"]');await click('#activityTableWrap [data-tbl-open]');await until(()=>evaluate('document.activeElement.matches("#activityListWrap [data-toggle-topic]") && document.activeElement.getAttribute("aria-expanded")==="true"'),'表格查看定位');await screenshot('audit-topic-expanded');});
  await issue('UI-19 侧栏 MCP 标签不裁断',async()=>{const g=await evaluate(`(()=>{const b=document.querySelector('#sideMcpBtn'),s=b.querySelector('span');return {text:s.textContent,right:s.getBoundingClientRect().right,container:document.querySelector('#sidebar').getBoundingClientRect().right,scroll:s.scrollWidth,width:s.clientWidth}})()`);assert.ok(g.right<=g.container+1&&g.scroll<=g.width+1&&!g.text.includes('http://'),JSON.stringify(g));});
  await issue('UI-20 后端搜索、禁用提示、群组计数及无匹配反馈',async()=>{await click('#runnerField');assert.match(await txt('#popList'),/即将支持/);assert.equal(await visible('#popSearchInput'),true);assert.equal(await evaluate('document.querySelectorAll("#popList [aria-disabled=true]").length'),2);await key('Escape');await view('activity');await click('#groupFilterField');assert.match(await txt('#popList'),/2 条/);await setInput('#popSearchInput','无匹配的群','input');assert.match(await txt('#popList'),/没有|无匹配|未找到|暂无/);});
  await issue('UI-21 保留用户展开的侧栏菜单',async()=>{await view('activity');await view('overview');assert.equal(await evaluate('document.querySelector("#sideActivityBtn").getAttribute("aria-expanded")'),'true');});
  await issue('自定义轮次拒绝无效值，保存和刷新后仍使用同一上限',async()=>{
    await view('settings');await click('[data-set-tab="guard"]');
    await click('#turnsCustom');
    const n=requests.length;
    for(const value of ['0','101','1.5','']) {
      await setInput('#customTurns',value,'input');await click('#saveTurns');
      await waitText('#toast','请输入 1 至 100 的整数');
    }
    assert.equal(requests.slice(n).filter(r=>r.method==='PUT').length,0);
    for(const value of [1,9,100]){
      await setInput('#customTurns',String(value),'input');await click('#saveTurns');
      await until(async()=>settings.guard.max_bot_turns===value && await evaluate('!document.querySelector("#saveTurns").disabled'),'自定义轮次保存');
    }
    await reset();await view('settings');await click('[data-set-tab="guard"]');
    assert.equal(await evaluate('document.querySelector("#customTurns").value'),'100');
    assert.ok(await visible('#customTurnRow'));await screenshot('guard-custom');
    await click('[data-turns="4"]');
    await until(async()=>settings.guard.max_bot_turns===4 && !(await visible('#customTurnRow')),'切回预设');
  });
  await issue('话题状态分类与计数同步，审批等待不混入处理中',async()=>{
    await view('activity');
    const initial=topic.status;
    try {
      for(const [status,label] of Object.entries({running:'处理中',sending:'待发送确认',t3_waiting:'待 T3 确认',active:'等待回复',done:'已完成',paused:'已暂停',error:'失败',escalated:'待拍板'})){
        await click('[data-sub-filter="all"]');
        topic.status=status;emit('topic.updated');
        await until(async()=> (await txt('#activityListWrap .topic-group')).includes(label),label);
        if (['running','active','escalated','done'].includes(status)){
          await click('[data-sub-filter="'+status+'"]');
          assert.equal(await evaluate('document.querySelectorAll("#activityListWrap .topic-group").length'),status==='done'?2:1);
        } else {
          await click('[data-sub-filter="running"]');await waitText('#activityListWrap','没有匹配的话题');
        }
      }
    } finally {topic.status=initial;}
  });
  await issue('UI-22 等待安装顶栏有重启提示，配置标签不折行',async()=>{update.status='ready';emit('update.changed');await waitText('#updateState','等待安装');assert.match(await txt('#updatePill'),/重启|安装/);await click('#updatePill');await send('Emulation.setDeviceMetricsOverride',{width:800,height:540,deviceScaleFactor:1,mobile:false});await delay(200);assert.equal(await visible('#feedURL'),false);await waitText('#view-settings','确认后才会安装并重启');await click('#updateSources summary');assert.ok(await visible('#mirrorPrefix'));assert.ok(await evaluate('["mirrorPrefix","feedURL"].every(id=>{const label=document.getElementById(id).previousElementSibling;return label.scrollWidth<=label.clientWidth+1 && label.getBoundingClientRect().height<25})'));await screenshot('audit-update-min');});
  await issue('UI-23 快捷面板版本号及退出冲突任务数量',async()=>{await click('#trayBtn');assert.match(await txt('#trayPop'),/1\.0\.0/);await click('#trayQuit');await waitText('#quitDetails',fixture);assert.match(await txt('#quitModal'),/1\s*(个|条|项)/);assert.match(await txt('#quitDetails'),/待拍板/);});
  await issue('UI-24 真实总人数、缺失元数据说明、相对时间及轮次警示',async()=>{await view('feishu');assert.match(await txt('#view-feishu'),/2\s*(人|位|名|个成员)/);assert.match(await txt('#view-feishu'),/设备、本机标识不可用/);assert.match(await txt('#groupList'),/群类型、成员数不可用/);await view('activity');assert.match(await txt('#activityListWrap'),/天前/);assert.match(await txt('#activityListWrap .turn-m'),/▲/);await click('#activityListWrap [data-toggle-topic]');await until(()=>visible('#activityListWrap .msg-h .num'),'消息时间');assert.ok(await evaluate('document.querySelector("#activityListWrap .msg-h .num").title.length>document.querySelector("#activityListWrap .msg-h .num").textContent.length'));});
  await issue('UI-25 单选控件有可访问选中状态',async()=>{await view('settings');await click('[data-set-tab="general"]');await evaluate('document.querySelector("#themeSeg [data-th=dark]").focus()');await key('Enter');await until(()=>evaluate('document.documentElement.dataset.theme==="dark"'),'键盘切换主题');assert.ok(await evaluate(`(()=>{const e=document.querySelector('#themeSeg .on');return ['aria-pressed','aria-checked','aria-selected'].some(a=>e.getAttribute(a)==='true')})()`));});
  await issue('UI-18 写入期间可观察的禁用或进度，刷新失败不冒充成功',async()=>{
    await view('settings');await click('[data-set-tab="guard"]');slowWrite=true;await click('[data-turns="6"]');await delay(100);
    try {assert.ok(await evaluate(`(()=>{const e=document.querySelector('[data-turns="2"]');return e.disabled || e.getAttribute('aria-disabled')==='true' || [...document.querySelectorAll('[role=status]')].some(e=>e.getClientRects().length&&/保存中|正在保存/.test(e.textContent))})()`));failGet='/api/settings';await delay(750);assert.ok(await evaluate('[...document.querySelectorAll("[role=status]")].some(e=>e.getClientRects().length&&/读取失败|刷新失败|无法刷新/.test(e.textContent))'));}finally{slowWrite=false;failGet='';await delay(650);}
  });
  // UI-02 真实 macOS 窗控另行验证，不能由这些样本推断通过。
});

// 与契约样本严格隔离；指定实际 Go 构建产物后才能运行，无替身、无真实外部服务。
test('真实 Go 离线服务：配置、导入拒绝及端口校验', {timeout:90000,skip:!process.env.KITCHEN_PASS_OFFLINE_BINARY},async t=>{
  const binary=chromiumPath();assert.ok(binary,'请指定 CHROMIUM_PATH');
  const probe=createServer();await new Promise(r=>probe.listen(0,'127.0.0.1',r));const port=probe.address().port;await new Promise(r=>probe.close(r));
  const dir=await mkdtemp(join(tmpdir(),'kp-audit-real-'));const profile=await mkdtemp(join(tmpdir(),'kp-audit-chrome-'));
  const app=spawn(process.env.KITCHEN_PASS_OFFLINE_BINARY,['--headless','--offline','--data-dir',dir,'--port',String(port)],{stdio:'ignore'});
  const proc=spawn(binary,['--headless','--disable-gpu','--no-first-run','--disable-background-networking','--disable-component-update','--no-proxy-server','--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1','--remote-debugging-port=0',`--user-data-dir=${profile}`,'about:blank'],{stdio:'ignore'});
  let cdp;t.after(async()=>{cdp?.close();proc.kill();app.kill();await delay(500);for(const p of [profile,dir])await rm(p,{recursive:true,force:true,maxRetries:5,retryDelay:100}).catch(()=>{});});
  const url=`http://127.0.0.1:${port}`;
  const api=async path=>{const r=await fetch(url+'/api/'+path);assert.ok(r.ok,`${path} ${r.status}`);return r.json();};
  await until(async()=>{try{return !!await api('overview')}catch{return false}},'真实离线服务启动');
  const portFile=join(profile,'DevToolsActivePort');await until(()=>existsSync(portFile),'Chromium 启动');
  const debug=(await readFile(portFile,'utf8')).split('\n')[0];const targets=await (await fetch(`http://127.0.0.1:${debug}/json/list`)).json();cdp=await connect(targets.find(x=>x.type==='page').webSocketDebuggerUrl);
  const {evaluate,send}=cdp;await send('Emulation.setDeviceMetricsOverride',{width:900,height:680,deviceScaleFactor:1,mobile:false});await send('Page.navigate',{url});
  const click=s=>evaluate(`document.querySelector(${JSON.stringify(s)}).click()`);
  const text=s=>evaluate(`document.querySelector(${JSON.stringify(s)})?.textContent||''`);
  await until(async()=>/未配置/.test(await text('#credentialStatus')),'真实空配置');
  await click('.side-item[data-view="settings"]');await click('[data-set-tab="guard"]');await click('[data-turns="6"]');await until(async()=>(await api('settings')).guard.max_bot_turns===6,'护栏真实保存');await until(async()=>/设置已保存/.test(await text('#toast')),'护栏保存及刷新结束');
  await click('.side-item[data-view="feishu"]');await click('#addMemberBtn');await evaluate('document.querySelector("#mmName").value="离线测试成员"');await click('#mmSaveBtn');await until(async()=>(await api('feishu')).colleagues?.some(m=>m.name==='离线测试成员'),'成员真实保存');
  await until(async()=>!(await evaluate('document.querySelector("#memberModal").getClientRects().length')),'成员弹窗关闭');
  await evaluate(`(()=>{const d=new DataTransfer();d.items.add(new File([JSON.stringify({allowed_groups:[],colleagues:[]})],'team.json',{type:'application/json'}));const i=document.querySelector('#teamImportFile');i.files=d.files;i.dispatchEvent(new Event('change',{bubbles:true}));})()`);
  await until(async()=>await evaluate('[...document.querySelectorAll("[role=dialog]")].some(e=>e.getClientRects().length&&/导入/.test(e.textContent))'),'真实服务导入预览');
  assert.equal((await api('feishu')).colleagues.length,1,'预览不得替换数据库');await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape'});await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape'});
  await until(async()=>!(await evaluate('[...document.querySelectorAll("[role=dialog]")].some(e=>e.getClientRects().length&&/导入/.test(e.textContent))')),'取消导入');assert.equal((await api('feishu')).colleagues.length,1,'取消导入不改变数据库');
  // 离线使用真实二进制验证配置切换、预览、留空保存，不调用外部模型。
  await click('[data-action="processing"]');
  await until(async()=>/离线模式/.test(await text('#procNotice')),'消息处理离线提示');
  // 授权说明可在离线时查看，但不能启动真实授权或清除未保存的 T3 凭证。
  await click('#procAuth > summary');
  assert.match(await text('#procAuth'),/所有项目和会话/);
  assert.equal(await evaluate('document.querySelector("#procLogin").disabled'),true);
  assert.equal(await evaluate('document.querySelector("#procForget").hidden'),true);
  await click('#procCleanup > summary');
  assert.match(await text('#procCleanup'),/Revoke/);
  assert.ok((await text('#procDir')).length>0);
  await click('#procAuth > summary');
  await evaluate('document.querySelector("#procMode").value="fresh";document.querySelector("#procMode").dispatchEvent(new Event("change"))');
  assert.equal(await evaluate('document.querySelector("#procModel").disabled'),true);
  await evaluate('document.querySelector("#procMode").value="topic";document.querySelector("#procMode").dispatchEvent(new Event("change"))');
  assert.equal(await evaluate('document.querySelector("#procModel").disabled'),false);
  await click('#procClear');await click('#procTry summary');
  await evaluate('document.querySelector("#procMessage").value="原始提问 {{sender}}"');
  await click('#procRender');
  await until(async()=>(await text('#procPreview'))==='原始提问 {{sender}}','留空只传原文');
  await click('#procSave');
  await until(async()=>!(await evaluate('document.querySelector("#processing").open')),'消息处理保存完成');
  assert.equal((await api('processing')).prompt,'');
  await click('#sideMcpBtn');await evaluate('(()=>{const i=document.querySelector("#mcpPort");i.focus();i.value="65536";i.dispatchEvent(new Event("change",{bubbles:true}));})()');await until(async()=>/65535/.test(await text('#toast')),'真实端口校验');assert.equal((await api('mcp/status')).port,port);
  assert.equal(await evaluate('document.querySelector("#mcpPort").value'),String(port));
});

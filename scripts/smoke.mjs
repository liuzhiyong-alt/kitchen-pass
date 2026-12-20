// 运行已构建的 Kitchen Pass，验证真实 HTTP、MCP 与临时持久化目录。
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from 'node:net';
import { once } from 'node:events';
import { setTimeout as delay } from 'node:timers/promises';

// 从系统选择测试端口，释放后由真实应用绑定。
async function freePort(){const reservation=createServer();reservation.listen(0,'127.0.0.1');await once(reservation,'listening');const {port}=reservation.address();await new Promise((resolve,reject)=>reservation.close(err=>err?reject(err):resolve()));return port;}
const executable=process.argv[2];
if(!executable)throw new Error('用法: node scripts/smoke.mjs <executable>');
const port=await freePort();
const dir=await mkdtemp(join(tmpdir(),'kitchen-pass-smoke-'));
const child=spawn(executable,['--headless','--offline','--data-dir',dir,'--port',String(port)],{stdio:['ignore','pipe','inherit']});
const exited=once(child,'exit');
let base=`http://127.0.0.1:${port}`;
const ready=new Promise((resolve,reject)=>{let output='';child.stdout.on('data',chunk=>{output+=chunk;if(output.includes(base))resolve();});child.once('error',reject);child.once('exit',code=>reject(new Error(`进程提前退出: ${code}`)));});
const timeout=setTimeout(()=>child.kill(),20000);

// 请求真实 API，验证 HTTP 状态和 JSON。
async function request(path,method='GET',body,headers={}){const r=await fetch(base+path,{method,headers:{...headers,...(body===undefined?{}:{'Content-Type':'application/json'})},...(body===undefined?{}:{body:JSON.stringify(body)}),signal:AbortSignal.timeout(10000)});return r;}
async function get(path){const r=await request(path);assert.equal(r.status,200,path);console.log(`HTTP 200 ${path}`);return r;}
async function put(path,method,body){const r=await request(path,method,body);assert.equal(r.status,200,path);return r.json();}
let session='';
// 使用标准 MCP 协议建立会话并调用工具，不访问真实飞书。
async function rpc(method,params,id){const r=await request('/mcp','POST',{jsonrpc:'2.0',method,...(params===undefined?{}:{params}),...(id===undefined?{}:{id})},{Accept:'application/json, text/event-stream',...(session?{'Mcp-Session-Id':session,'MCP-Protocol-Version':'2025-06-18'}:{})});if(method==='initialize')session=r.headers.get('Mcp-Session-Id');if(id===undefined){assert.equal(r.status,202);return null;}assert.equal(r.status,200);return r.json();}
try{
 await ready;
 assert.ok(/<title>kitchen pass<\/title>/i.test(await (await get('/')).text()),'正式 UI 标题');
 for(const path of ['/api/overview','/api/topics','/api/feishu','/api/mcp/status','/api/settings','/api/update/status'])await (await get(path)).json();
 const init=await rpc('initialize',{protocolVersion:'2025-06-18',capabilities:{},clientInfo:{name:'smoke',version:'1'}},1);assert.equal(init.result.protocolVersion,'2025-06-18');assert.ok(session);
 await rpc('notifications/initialized');
 const tools=await rpc('tools/list',{},2);assert.deepEqual(tools.result.tools.map(tool=>tool.name).sort(),[
  'feishu_list_colleagues','feishu_ask_colleague','feishu_read_thread','feishu_reply_thread',
  'kitchen_status','kitchen_catalog','kitchen_group_members','kitchen_topics',
  'kitchen_preview_config','kitchen_apply_config','kitchen_control_topic',
 ].sort());
 // 离线进程能预览同一批改动，但无原生确认能力，整批必须保持未写入。
 const snapshot=async id=>(await rpc('tools/call',{name:'kitchen_status',arguments:{}},id)).result.structuredContent;
 const before=await snapshot(10);
 const patch={max_bot_turns:7,listening:false};
 const preview=await rpc('tools/call',{name:'kitchen_preview_config',arguments:patch},11);
 assert.deepEqual(preview.result.structuredContent.patch,patch);
 assert.equal(preview.result.structuredContent.applied,false);
 assert.equal(preview.result.structuredContent.changed,true);
 assert.deepEqual(await snapshot(12),before);
 const refused=await rpc('tools/call',{name:'kitchen_apply_config',arguments:patch},13);
 assert.equal(refused.result.isError,true);
 assert.deepEqual(await snapshot(14),before);
 const listed=await rpc('tools/call',{name:'feishu_list_colleagues',arguments:{}},3);assert.deepEqual(listed.result.structuredContent.colleagues,[]);console.log('MCP 初始化、11 项工具发现、配置预览及无界面写入拒绝、通讯录读取通过');
 await put('/api/feishu/credentials','PUT',{app_id:'offline_test',app_secret:'test-only',bot_name:'test'});
 await put('/api/feishu/team/import','POST',{allowed_groups:[{id:'oc_test',name:'验收群',enabled:true}],colleagues:[{id:'member',name:'同事',bot_open_id:'ou_test',user_open_id:'ou_human'}]});
 const rejected=rpc('tools/call',{name:'feishu_ask_colleague',arguments:{colleagues:['同事'],title:'测试',question:'不发送',chat_id:'oc_test'}},4);
 let pending;for(let i=0;i<30;i++){pending=await (await request('/api/approvals')).json();if(pending.length)break;await delay(50);}
 assert.equal(pending.length,1);assert.ok(pending[0].target.includes('验收群'));assert.ok(pending[0].content.includes('不发送'));
 const blocked=await request('/api/approvals/'+pending[0].id,'POST',{allow:true});assert.equal(blocked.status,403);
 const noNative=await request('/api/approvals/'+pending[0].id,'POST',{allow:true},{Origin:base});assert.equal(noNative.status,403);
 const denied=await request('/api/approvals/'+pending[0].id,'POST',{allow:false},{Origin:base});assert.equal(denied.status,200);assert.equal((await rejected).result.isError,true);assert.deepEqual(await (await request('/api/approvals')).json(),[]);console.log('MCP 外发请求需本地确认，拒绝后未发送');
 const next=await freePort();const change=await put('/api/mcp/config','PUT',{bind:'127.0.0.1',port:next});assert.equal(change.rebound,true);base=`http://127.0.0.1:${next}`;const status=await (await get('/api/mcp/status')).json();assert.equal(status.port,next);console.log('实际监听端口切换通过');
 const response=await request('/api/app/quit','POST',{});assert.equal(response.status,200);assert.equal((await response.json()).ok,true);const [code]=await exited;assert.equal(code,0);console.log('应用退出状态 0');
}finally{clearTimeout(timeout);if(child.exitCode===null){child.kill();await exited;}await rm(dir,{recursive:true,force:true});}

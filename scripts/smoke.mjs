// 运行已构建的 Kitchen Pass，验证真实 HTTP 与临时持久化目录。
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from 'node:net';
import { once } from 'node:events';

const executable = process.argv[2];
if (!executable) throw new Error('用法: node scripts/smoke.mjs <executable>');
const reservation = createServer();
reservation.listen(0, '127.0.0.1');
await once(reservation, 'listening');
const {port} = reservation.address();
await new Promise((resolve,reject)=>reservation.close(err=>err?reject(err):resolve()));
const dir = await mkdtemp(join(tmpdir(),'kitchen-pass-smoke-'));
const child = spawn(executable,['--headless','--data-dir',dir,'--port',String(port)],{stdio:['ignore','pipe','inherit']});
const exited = once(child,'exit');
const base = `http://127.0.0.1:${port}`;

// 等实际进程启动，超时或进程退出时报告失败。
const ready = new Promise((resolve,reject)=>{
  let output='';
  child.stdout.on('data',chunk=>{output+=chunk; if(output.includes(base))resolve();});
  child.once('error',reject);child.once('exit',code=>reject(new Error(`进程提前退出: ${code}`)));
});
const timeout = setTimeout(()=>child.kill(),15000);
async function get(path){const response=await fetch(base+path,{signal:AbortSignal.timeout(3000)});assert.equal(response.status,200,path);console.log(`HTTP 200 ${path}`);return response;}
try{
  await ready;
  assert.ok(/<title>kitchen pass<\/title>/i.test(await (await get('/')).text()),'正式 UI 标题');
  for(const path of ['/api/overview','/api/topics','/api/feishu','/api/mcp/status','/api/settings','/api/update/status'])await (await get(path)).json();
  const response=await fetch(base+'/api/app/quit',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}',signal:AbortSignal.timeout(3000)});
  assert.equal(response.status,200);assert.equal((await response.json()).ok,true);
  const [code] = await exited; assert.equal(code,0); console.log('应用退出状态 0');
}finally{
  clearTimeout(timeout);if(child.exitCode===null){child.kill();await exited;}
  await rm(dir,{recursive:true,force:true});
}

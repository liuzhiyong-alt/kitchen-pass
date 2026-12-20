// 离线原型。所有操作只影响本页，示例配置不写入本机服务。
const $ = document.querySelector.bind(document)
const root = document.documentElement
const icons = {
 logo:'M6 14a5 5 0 0 1 0-10 6 6 0 0 1 12 0 5 5 0 0 1 0 10v7H6z M6 17h12M10 14l-1-4m5 4 1-4',
 screen:'M3 4h18v13H3z M8 21h8m-4-4v4',
 target:'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M16 12a4 4 0 1 1-8 0 4 4 0 1 1 8 0M12 12l9-9',
 edit:'M12 4H4v16h16v-8M9 15l1-4L19 2l3 3-9 9z',
 shield:'M12 2 3 6v6q1 6 9 10 8-4 9-10V6zM8 12l3 3 5-6',
 home:'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
 chat:'M4 4h16q2 0 2 2v10q0 2-2 2H9l-6 4V6q0-2 1-2M8 9h9M8 13h5',
 team:'M13 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0M2 20q0-6 7-6t7 6M17 5q6 3 0 6m1 4q4 1 4 5',
 plug:'M8 3v5m8-5v5M4 8h16M6 8v5a6 6 0 0 0 12 0V8m-6 11v3',
 settings:'M3 7h4m4 0h10M3 17h10m4 0h4M11 7a2 2 0 1 1-4 0 2 2 0 1 1 4 0M17 17a2 2 0 1 1-4 0 2 2 0 1 1 4 0'
}
/** 输出装饰图标，文字独立提供操作名称。 */
function icon(name){
 return '<svg aria-hidden="true" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.75" stroke-linejoin="round" stroke-linecap="round" fill="none"><path d="'+icons[name]+'"/></svg>'
}
for(const el of document.querySelectorAll('[data-icon]')) el.innerHTML=icon(el.dataset.icon)
const params=new URLSearchParams(location.search)
const names=['总览','话题','飞书与团队','MCP 服务','设置']
const modes=$('#mode'), work=$('#workspace'), promptBox=$('textarea')
const template='请结合当前问题和可查证的上下文，给出适合回复到原话题的结论。信息不足时说明需要补充的内容。'
const vars={message:'登录超时的问题有进展吗？',sender:'林一',group:'研发协作群',topic:'登录超时排查',history:'已确认仅在切换账号后出现。',time:'今天 10:24'}
const themes=['A 原生克制','B 靛蓝精致','C 青绿清爽']
let page=5
/** 只换色彩，保留表单及当前页面。 */
function theme(key,night){
 root.dataset.theme=key
 root.classList.toggle('night',night)
 $('#dark').textContent=night?'切换浅色':'切换深色'
 for(const btn of $('#themes').children) btn.setAttribute('aria-pressed',btn.textContent[0]===key)
}
for(const [i,name] of themes.entries()){
 const btn=document.createElement('button')
 btn.innerHTML='<i style="background:'+['#333','#5146e5','#008571'][i]+'"></i>'+name
 btn.onclick=()=>theme(name[0],root.classList.contains('night'))
 $('#themes').append(btn)
}
/** 切换明暗模式。 */
function toggle(){theme(root.dataset.theme,!root.classList.contains('night'))}
$('#dark').onclick=toggle
/** 固定会话继承配置，新建策略才允许自行选择。 */
function sync(){
 const fixed=modes.selectedIndex>=2
 $('#target').hidden=!fixed
 for(const el of [$('#model'),$('#project'),work]) el.disabled=fixed
 if(fixed){
  $('#model').selectedIndex=work.selectedIndex=0
  $('#project').selectedIndex=$('#thread').selectedIndex
 }
 $('#hint').textContent=['首次提问新建会话，追问在原会话继续。','每条提问都新建会话，不继承上次对话。','所有提问共享会话历史，仅适用于同一信任范围。','保留会话记录，每次提问不继承之前的对话。'][modes.selectedIndex]
 $('#inherit').innerHTML=fixed?'项目、工作区和模型跟随所选会话。':[
 '使用当前检出，包含未提交的改动。',
 '<label>指定工作副本<select><option>review · 已登记工作树</option></select></label>',
 '<label>基线分支<select><option>main</option></select></label>需本机授权创建独立检出，完成后由你清理。'
 ][work.selectedIndex]
}
for(const el of [modes,work,$('#thread')]) el.onchange=sync
promptBox.value=template
$('#reset').onclick=()=>promptBox.value=template
$('#clear').onclick=()=>promptBox.value=''
for(const key of Object.keys(vars)){
 const btn=document.createElement('button')
 btn.textContent='{{'+key+'}}'
 btn.onclick=()=>{
  promptBox.setRangeText(btn.textContent,promptBox.selectionStart,promptBox.selectionEnd,'end')
  promptBox.focus()
 }
 $('#vars').append(btn)
}
/** 显示本地预览，不调用模型。 */
function popup(html){
 $('#detail').innerHTML=html
 $('dialog').showModal()
}
$('#preview').onclick=()=>{
 const raw=promptBox.value.trim()
 const target=modes.selectedIndex>=2?$('#thread').value:$('#project').value
 popup('<h2>预览消息 · '+target+'</h2><p>'+modes.value+'　/　'+$('#model').value+'</p><blockquote></blockquote><p>仅演示渲染，不执行或回发。'+(raw.includes('{{history}}')?'已显式附带话题历史。':'')+'</p>')
 // 用户输入只作为文本显示，变量单次展开。
 $('blockquote').textContent=(raw+(raw.includes('{{message}}')?'':'\n\n{{message}}')).trim().replace(/{{(\w+)}}/g,(token,key)=>Object.hasOwn(vars,key)?vars[key]:token)
}
$('#save').onclick=()=>popup('<h2>配置预览已保留</h2><p>仅本页有效，刷新后重置。自动处理仍关闭。</p>')
/** 构建列表，状态保留文字说明。 */
function row(title,desc,end=''){
 return '<div class="row"><div><b>'+title+'</b><small>'+desc+'</small></div>'+end+'</div>'
}
const topics=row('登录超时排查','研发协作群 · 林一　10:24','<b class="warn">待确认</b>')
const recent=row('更新发布清单','发布协作群 · 09:42','<span class="good">已回复</span>')+row('同步需求评审记录','产品讨论群 · 09:16','已结束')
const samples=[
 '<div class="stats">'+['今日提问','已回复','待确认'].map((v,i)=>'<div class="card">'+v+'<b>'+[18,16,2][i]+'</b></div>').join('')+'</div><div class="card"><h2>最近话题</h2>'+topics+recent+'</div>',
 '<div class="card">'+topics+'<blockquote>登录超时的问题有进展吗？</blockquote><h2>回复草稿</h2><p>已确认切换账号后可以复现，正在核对登录日志。请补充出现问题的客户端版本。</p><button class="secondary" data-go="review">查看确认流程</button></div><div class="card">'+recent+'</div>',
 '<div class="card"><h2>飞书应用</h2>'+row('研发协作','应用凭证 · 已配置','<button data-go="auth">查看凭证</button>')+row('消息处理','自动处理已暂停','<button data-go="config">配置消息处理 ›</button>')+'</div><div class="card"><h2>协作群</h2>'+row('研发协作群','12 位成员','<span class="good">已启用</span>')+row('发布协作群','8 位成员','已暂停')+'</div>',
 '<div class="card">'+row('本地 MCP 服务','无法读取服务状态','<b class="warn">待检查</b>')+row('外部客户端','尚未收到连接信息','未知')+'</div>',
 '<div class="card">'+row('外观','切换所有页面的明暗模式','<button data-go="toggle">切换主题</button>')+row('开机启动','登录后自动打开 Kitchen Pass','<span class="switch on" aria-label="开"></span>')+row('回复前确认','在本机确认后再发送','<span class="switch on" aria-label="开"></span>')+'</div>'
]
/** 在原型内切换页面，保持消息处理草稿。 */
function show(index){
 page=index
 const config=index===5
 $('#config').hidden=$('#bar').hidden=!config
 $('#other').hidden=config
 $('#crumb').innerHTML=config?'<button data-go="team">飞书与团队</button>　›　消息处理':'Kitchen Pass　›　'+names[index]
 for(const [i,btn] of Array.from($('nav').children).entries()) btn.classList.toggle('active',i===(config?2:index))
 if(!config) $('#other').innerHTML='<h1>'+names[index]+'</h1><p>'+['今天的消息处理情况','查看提问、处理记录和回复草稿','管理应用连接、处理目标和协作范围','查看本机服务和连接状态','管理本机偏好'][index]+'</p>'+samples[index]
}
for(const [i,title] of names.entries()){
 const btn=document.createElement('button')
 btn.innerHTML=icon(['home','chat','team','plug','settings'][i])+title
 btn.onclick=()=>show(i)
 $('nav').append(btn)
}
$('#open').onclick=()=>show(5)
$('#back').onclick=()=>show(2)
document.addEventListener('click',event=>{
 switch(event.target.dataset.go){
  case 'toggle': toggle();break
  case 'team': show(2);break
  case 'config': show(5);break
  case 'review': popup('<h2>本机确认</h2><p>核对群、话题和回复内容后，在本机确认发送。预览不发送消息。</p>');break
  case 'auth': popup('<h2>应用凭证</h2><label>App ID<input disabled value="cli_demo"></label><br><label>App Secret<input disabled value="••••••••••••"></label><p>仅作样式展示。请勿在原型中输入真实凭证。</p>');break
 }
})
document.body.classList.toggle('shot',params.has('shot'))
theme(params.get('theme')||'A',params.has('dark'))
sync()
show(Number(params.get('page')??5))

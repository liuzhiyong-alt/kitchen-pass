/* 单应用的消息处理编辑器。弹窗草稿与后台状态刷新分离。 */
(() => {
  // 说明与 eventPrompt 和 RenderPrompt 的实际取值、追加规则保持一致。
  const variables = {
    message:'当前提问的正文。未插入此变量时，正文会自动追加到提示词末尾。',
    sender:'当前消息的发送者姓名。历史中找不到当前消息时使用发送者 ID。',
    group:'当前话题所在的飞书群名称。',
    topic:'当前飞书话题的标题。',
    history:'本话题已记录的其他消息，每行按“发送者：正文”排列，不含当前提问。仅插入此变量时带入。',
    time:'当前消息的发送时间，按本机时区显示，格式为 YYYY-MM-DD HH:mm。'
  };
  const dialog = document.createElement('dialog');
  dialog.id = 'processing';
  dialog.setAttribute('aria-labelledby','procTitle');
  dialog.innerHTML = `
    <header><strong id="procTitle">消息处理</strong><small>本机 · T3 Code</small>
      <button class="text-btn push" id="procRefresh">刷新</button>
      <button class="pop-btn" id="procClose" aria-label="关闭消息处理">×</button>
    </header>
    <div class="proc-body">
      <details class="proc-card" id="procAuth">
        <summary><b>T3 授权</b>　<small id="procStatus" role="status"></small></summary>
        <p>Kitchen Pass 可读取本机 T3 所有项目和会话。指定目标只限制任务投递范围。授权通常有效 30 天，到期后需重新确认。</p>
        <p>在 T3 设置 → 共享与访问（Sharing &amp; access）获取配对码，粘贴到授权页。建议选择 Supervised，命令和文件修改需审批。Read only 仅能浏览。</p>
        <div class="proc-row"><button class="pop-btn primary" id="procLogin">授权 T3</button>
          <button class="text-btn" id="procForget">断开本机连接</button></div>
        <details id="procCleanup"><summary>撤销授权与换机清理</summary>
          <p>在旧电脑的 T3「共享与访问」中找到 Kitchen Pass，点击 Revoke 立即撤销。断开本机连接只会清除已保存的 T3 凭证并停用自动处理。</p>
          <p>换机前可清除本机 T3 和飞书凭证，同时停止监听。此操作保留配置与历史，不影响飞书 CLI。卸载时如需彻底清理，请先退出程序，备份后删除以下目录。</p>
          <code id="procDir"></code>
          <button class="pop-btn" id="procClearCredentials">清除本机凭证</button>
        </details>
      </details>
      <div class="proc-card">
        <label>会话策略<select class="inp" id="procMode">
          <option value="topic">每个飞书话题独立会话</option><option value="new">每次运行新建会话</option>
          <option value="continue">在同一会话中继续对话</option><option value="fresh">在同一会话中运行，每次使用全新上下文</option>
        </select></label>
        <small id="procHint"></small>
        <div class="proc-grid">
          <label>项目<select class="inp" id="procProject"></select></label>
          <label id="procTarget">目标会话<select class="inp" id="procThread"></select></label>
          <label>工作区<select class="inp" id="procWorkspace">
            <option value="root">使用项目工作副本</option><option value="existing_worktree">使用指定工作副本</option>
            <option value="worktree">创建新工作树</option><option value="inherit" hidden>跟随已有会话</option>
          </select></label>
          <label id="procTreeRow">指定工作副本<select class="inp" id="procTree"></select></label>
          <label id="procBaseRow">基线分支<input class="inp" id="procBase" placeholder="例如 main"></label>
          <label>模型<select class="inp" id="procModel"></select><small id="procModelStatus" role="status"></small></label>
        </div>
        <small id="procAccess"></small>
        <div id="procHandoffRow" hidden>
          <label><input type="checkbox" id="procHandoff">允许主控移交话题</label>
          <small>主控只回复【移交】时，在同一项目工作副本创建受监督会话。它接手本次提问和后续追问，主控可处理其他话题。本机测试仅试跑主控。</small>
        </div>
      </div>
      <div class="proc-card">
        <div class="proc-row"><label for="procPrompt"><b>提示词</b>　<small>可选</small></label>
          <button class="text-btn push" id="procDefault">恢复默认</button><button class="text-btn" id="procClear">清空</button></div>
        <textarea class="inp" rows="2" id="procPrompt" placeholder="留空只传入提问"></textarea>
        <div class="proc-row proc-vars"><small>插入变量</small>${Object.entries(variables).map(([k,tip])=>`
          <button data-var="${k}" aria-describedby="tip-${k}">{{${k}}}</button>
          <span role="tooltip" id="tip-${k}">${tip}</span>`).join('')}</div>
      </div>
      <div class="proc-card">
        <div class="proc-row"><label><input type="checkbox" id="procEnable"><b>自动处理</b></label><small id="procReplyHint"></small></div>
        <details id="procTry"><summary>消息预览与本机测试</summary>
          <textarea id="procMessage" class="inp" aria-label="测试消息" placeholder="输入一条测试提问，不会发到飞书"></textarea>
          <div class="proc-row"><button class="pop-btn" id="procRender">预览消息</button><button class="pop-btn" id="procRun">测试运行</button></div>
          <div id="procPreview" role="status"></div>
        </details>
      </div>
    </div>
    <footer><div id="procNotice" role="status"></div><button class="pop-btn" id="procCancel">取消</button>
      <button class="pop-btn primary" id="procSave">保存配置</button></footer>`;
  document.body.append(dialog);
  const field = key => $('proc'+key);
  const val = key => field(key).value;
  const notice = message => text('procNotice',message);
  const fixed = () => ['continue','fresh'].includes(val('Mode'));
  let original, catalog, revision = 0, testing = false;
  const thread = () => list(catalog?.threads).find(t=>t.id===val('Thread'));
  const modelKey = m => m.model || m.id ? JSON.stringify([m.provider,m.model || m.id]) : '';

  // 失效的已存 ID 留在原位，禁止自动选中第一个结果。
  function options(key,items,selected,placeholder) {
    const el=field(key);
    el.replaceChildren(new Option(placeholder,''));
    // 下拉项保留短编号，区分同名项目和会话。
    const showID=key==='Project'||key==='Thread';
    for(const item of list(items)) {
      const label=item.name||item.id;
      const opt=new Option(showID?label+' · '+item.id.slice(-6):label,item.id);
      opt.title=label+' · '+item.id;
      el.add(opt);
    }
    if(selected && ![...el.options].some(o=>o.value===selected)) el.add(new Option('待核对 · '+selected,selected));
    el.value=selected||'';
  }

  // 会话继承项由实际目录决定，切换策略时清除互斥选择。
  function update() {
    const t=thread(), inherit=fixed();
    text('procHint', {topic:'首次提问新建会话，同一话题的追问继续使用它。',new:'每次提问独立处理，会话数量会增加。',continue:'不同提问会共享历史，请只在同一信任范围内使用。',fresh:'保留会话记录，每次提问不继承之前的对话。'}[val('Mode')]);
    field('Target').hidden=!inherit;
    if(t && t.runtime_mode!=='approval-required')field('Handoff').checked=false;
    field('HandoffRow').hidden=val('Mode')!=='continue'||t?.runtime_mode!=='approval-required';
    field('Workspace').disabled=field('Model').disabled=inherit;
    if(inherit) {
      field('Workspace').value='inherit';
      options('Model',[], '', t?.model || '跟随已有会话');
    } else if(val('Workspace')==='inherit'){
      field('Workspace').value='root';
      models('');
    }
    const ws=val('Workspace');
    field('TreeRow').hidden=ws!=='existing_worktree';
    field('BaseRow').hidden=ws!=='worktree';
    const help={root:'读取当前检出，包含未提交修改。',worktree:'从基线创建独立检出，需自行清理。',existing_worktree:'使用已登记的工作树，不创建目录。'};
    const permissions={'approval-required':'Supervised · 需审批','auto-accept-edits':'自动接受编辑','auto':'自动审批','full-access':'完全访问 · 可修改本机文件'};
    text('procAccess',inherit ? '权限 · '+(permissions[t?.runtime_mode]||t?.runtime_mode||'请选择会话')+'　工作区和模型跟随所选会话。' : '权限 · Supervised　'+help[ws]);
  }

  // 保存提供商与模型的组合，避免同名模型串用。
  function models(selected){
    options('Model',list(catalog?.models).map(m=>({id:modelKey(m),name:m.provider+' · '+m.name})),selected,'项目默认模型');
  }

  // 授权有效期来自 T3，能否读取项目以本次实际请求为准。
  function showAuth(info, connected) {
    const expiry=info.t3_expires_at*1000;
    const expired=expiry>0 && expiry<=Date.now();
    const status=info.offline?'离线模式':connected?'已连接':expired?'授权已过期':info.t3_saved?'已保存授权，连接待确认':'未授权';
    const date=expiry>0&&!expired?' · '+new Date(expiry).toLocaleString('zh-CN')+' 到期':'';
    text('procStatus',status+date);
    field('Forget').hidden=!info.t3_saved;
    field('Login').disabled=info.offline;
    text('procLogin',info.t3_saved?'重新授权':'授权 T3');
    text('procDir',info.data_dir||'');
  }

  // WebKit 可能不显示 window.confirm。用独立的模态框覆盖编辑器，关闭时默认取消。
  async function confirmProcessing(title, details, label, destructive=false) {
    if (!dialog.open || field('Confirm')) return false;
    const box=document.createElement('dialog');
    box.id='procConfirm';
    box.setAttribute('aria-labelledby','procConfirmTitle');
    box.setAttribute('aria-describedby','procConfirmDetails');
    box.innerHTML=`
      <strong id="procConfirmTitle"></strong>
      <p id="procConfirmDetails"></p>
      <footer><button id="procReject" class="pop-btn" type="button" autofocus>取消</button>
        <button id="procAccept" class="pop-btn" type="button"></button></footer>
    `;
    document.body.append(box);
    // 项目、会话名称来自 T3，只能按纯文本展示。
    text('procConfirmTitle',title);
    text('procConfirmDetails',details);
    text('procAccept',label);
    field('Accept').classList.add(destructive?'danger':'primary');
    try {
      // 明确点击才算同意，Esc 只取消本层，不能连带关闭下层编辑器。
      const accepted=await new Promise(resolve=>{
        field('Accept').onclick=()=>resolve(true);
        field('Reject').onclick=()=>resolve(false);
        box.oncancel=()=>resolve(false);
        box.onkeydown=event=>{
          if(event.key!=='Escape')return;
          event.preventDefault();
          event.stopPropagation();
          resolve(false);
        };
        box.showModal();
      });
      return dialog.open && accepted;
    } finally {
      box.close();
      box.remove();
    }
  }

  // 清理动作独立于表单保存，避免把未提交的编辑一起写入。
  async function forgetCredentials(scope) {
    const action=scope==='all'?'清除本机 T3 和飞书凭证并停止监听':'清除本机 T3 凭证';
    if(testing)return;
    const warning='自动处理将关闭，未保存的编辑将丢失。T3 端仍需单独撤销授权。';
    if(!await confirmProcessing(action,warning,'确认清除',true))return;
    try {
      await request('credentials/clear','POST',{scope,confirmed:true});
      dialog.close();
      showToast('已清除本机凭证。请在 T3「共享与访问」撤销授权。');
      await Promise.all([refresh.overview(),refresh.feishu(),refresh.settings()]);
    } catch(e){notice(e.message)}
  }

  // 模型发现与项目列表独立返回。迟到的结果不得覆盖用户刚选的模型或项目。
  async function loadModels(current) {
    text('procModelStatus','正在读取模型…');
    try {
      const result=await request('t3/catalog?part=models');
      if(current!==revision)return;
      catalog.models=result.models;
      if(!fixed())models(val('Model'));
      text('procModelStatus','');
    } catch {
      if(current===revision)text('procModelStatus','模型列表暂时无法读取，可用项目默认模型或已有会话。请稍后刷新。');
    }
  }

  // 同项目刷新期间保留候选和选择。切换项目只沿用全局项目列表。
  async function loadCatalog(p) {
    const current=++revision;
    if(!catalog||catalog.project!==p.project_id){
      catalog={project:p.project_id,projects:list(catalog?.projects)};
      options('Project',catalog.projects,p.project_id,'选择项目');
      options('Thread',[],p.thread_id,'选择会话');
      options('Tree',[],p.workspace==='existing_worktree'?p.worktree:'','选择工作副本');
      models(modelKey(p));
      update();
    }
    notice('正在读取 T3…');
    loadModels(current);
    try {
      const result=await request('t3/catalog?part=targets&project='+pathID(p.project_id));
      if(current!==revision)return;
      const {projects,threads,worktrees}=result;
      Object.assign(catalog,{projects,threads,worktrees});
      showAuth(original,true);
      options('Project',projects,val('Project'),'选择项目');
      options('Thread',threads,val('Thread'),'选择会话');
      options('Tree',worktrees,val('Tree'),'选择工作副本');
      update();
      notice(projects.length?'更换目标后，已有话题不会自动迁移。':'请先在 T3 创建项目。');
    } catch(e){
      if(current!==revision)return;
      // 已保存的项目可能被归档，或会话列表暂时超时。仍需允许用户改选其他项目。
      if(p.project_id){
        try{
          const result=await request('t3/catalog?part=targets');
          if(current!==revision)return;
          catalog.projects=list(result.projects);
          options('Project',catalog.projects,val('Project'),'选择项目');
          showAuth(original,true);
          notice('当前项目的会话或工作区不可用，请刷新或改选其他项目。');
          return;
        }catch{if(current!==revision)return;}
      }
      showAuth(original,false);
      notice(e.status?e.message:'暂时无法读取 T3 项目和会话，请刷新重试。');
    }
  }

  // 下拉框只决定目标，飞书消息内容始终单独传递。
  function draft() {
    const [provider,model]=JSON.parse(val('Model')||'["",""]');
    const p={enabled:field('Enable').checked,strategy:val('Mode'),project_id:val('Project')};
    if(!field('HandoffRow').hidden && field('Handoff').checked)p.handoff=true;
    if(fixed()) return {...p,thread_id:val('Thread'),runtime_mode:thread()?.runtime_mode||original.processing.runtime_mode};
    const workspace=val('Workspace');
    return {...p,provider,model,workspace,worktree:workspace==='worktree'?val('Base').trim():workspace==='existing_worktree'?val('Tree'):''};
  }

  // 真实调用须明确确认目标，预览只做本机模板替换。
  async function submit(action) {
    if(testing||!original)return;
    const processing=draft(),run=action==='test',save=!action;
    const confirmed=run||(save&&processing.enabled);
    if(confirmed){
      if(!processing.project_id)return notice('请选择 T3 项目。');
      if(!catalog?.projects.some(item=>item.id===processing.project_id)||fixed()&&!thread())return notice('请先刷新并选择可用目标。');
      const target=field('Project').selectedOptions[0].text+(fixed()?' / '+field('Thread').selectedOptions[0].text:'');
      const risk=processing.runtime_mode==='full-access'?'此会话拥有完全访问权限，可能修改文件或调用工具。':'执行权限与工具审批由 T3 管理。';
      const impact=run?'本次测试会写入 T3 会话并消耗模型用量，不回发飞书。':'已登记的成员在获准群内 @ 机器人后，T3 将自动生成回复并直接发回原话题，无需逐条确认。';
      const details=[impact,'目标：'+target,risk,field('Access').textContent].join('\n');
      if(!await confirmProcessing(run?'运行本机测试':'启用自动处理',details,run?'确认运行':'确认保存'))return;
    }
    testing=true;
    field('Save').disabled=field('Run').disabled=true;
    notice(run?'等待 T3 返回。如需审批，请在 T3 确认，超时前会自动取回本轮结果。':'正在处理…');
    try {
      const result=await request('processing'+(action?'/'+action:''),save?'PUT':'POST',{app_id:original.app_id,processing,prompt:val('Prompt'),message:val('Message'),confirmed});
      if(save){ dialog.close();showToast('消息处理配置已保存');await Promise.all([refresh.settings(),refresh.overview()]);return; }
      text('procPreview',result.content||'未填写消息');
      notice(run?'已完成本机测试，未发送到飞书。':'仅预览，未调用 T3。');
      field('Preview').scrollIntoView({block:'nearest'});
    } catch(e){notice(e.message)}
    finally {testing=false;field('Save').disabled=field('Run').disabled=false}
  }

  // 重新打开时只恢复持久配置，测试消息及回复不落入配置。
  async function openEditor(){
    if(testing)return showToast('本机测试仍在运行');
    try{
      original=await request('processing');
      const p=original.processing;
      field('Mode').value=p.strategy;
      field('Handoff').checked=!!p.handoff;
      field('Workspace').value=p.workspace||'root';
      field('Base').value=p.workspace==='worktree'?p.worktree:'';
      field('Prompt').value=original.prompt;
      field('Enable').checked=p.enabled;
      const legacy=p.enabled&&!p.auto_reply_confirmed;
      text('procReplyHint',(legacy?'旧版仍需逐条确认。重新保存后，已有机器人自动讨论授权需重新设置。':'')+'自动处理包含自动发送，真人 @ 后直接回复原话题。机器人连续讨论需另行授权。');
      field('Try').open=false;
      field('Message').value='';
      text('procPreview','');
      field('Auth').open=!original.offline&&!original.t3_saved;
      field('Cleanup').open=false;
      showAuth(original,false);
      dialog.showModal();
      dialog.querySelector('.proc-body').scrollTop=0;
      catalog=null;
      await loadCatalog(p);
    }catch(e){showToast(e.message)}
  }

  document.querySelector('[data-action="processing"]').onclick=openEditor;
  $("setupT3").addEventListener('click',openEditor);
  field('Project').onchange=()=>{field('Handoff').checked=false;return loadCatalog({...draft(),thread_id:'',worktree:'',provider:'',model:''});};
  for(const key of ['Mode','Thread','Workspace'])field(key).onchange=()=>{if(key!=='Workspace')field('Handoff').checked=false;update()};
  for(const key of ['Cancel','Close'])field(key).onclick=()=>dialog.close();
  for(const btn of dialog.querySelectorAll('[data-var]'))btn.onclick=()=>{
    const el=field('Prompt');
    el.setRangeText(btn.textContent,el.selectionStart,el.selectionEnd,'end');el.focus();
  };
  field('Default').onclick=()=>field('Prompt').value=original.default_prompt;
  field('Clear').onclick=()=>field('Prompt').value='';
  // 从授权页返回时只刷新凭证元数据，保留表单草稿和最初的应用绑定。
  field('Refresh').onclick=async()=>{
    try {
      const info=await request('processing');
      original.t3_saved=info.t3_saved;
      original.t3_expires_at=info.t3_expires_at;
      await loadCatalog(draft());
    } catch(e){notice(e.message)}
  };
  field('Forget').onclick=()=>forgetCredentials('t3');
  field('ClearCredentials').onclick=()=>forgetCredentials('all');
  field('Save').onclick=()=>submit('');
  field('Render').onclick=()=>submit('preview');
  field('Run').onclick=()=>submit('test');
  field('Login').onclick=async()=>{
    try {
      await openExternal('t3');
      notice('在 T3「共享与访问」获取配对码，授权后点击刷新。只读授权仅可浏览。');
    } catch(e){notice(e.message)}
  };
})();

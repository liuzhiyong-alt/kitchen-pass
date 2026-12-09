/* 用户操作与 API 交互。仅在请求成功后改变界面上的持久状态。 */
const on = (id, handler) => $(id).addEventListener('click',handler);
const bind = (selector, handler) => all(selector).forEach(b => b.addEventListener('click',() => handler(b)));
const value = id => $(id).value.trim();
const updateSettings = (section, patch) => mutate('settings','PUT',{[section]:patch},['settings','overview'],'设置已保存');

// 剪贴板成功才提示已复制，失败不能冒充成功。
async function copy(value) {
  if (!value) return showToast('暂无可复制内容');
  try { await navigator.clipboard.writeText(value); showToast('已复制'); }
  catch { showToast('复制失败，请检查剪贴板权限'); }
}

// 导航、主题及侧栏配置持久化到 settings。
function bindNavigation() {
  bind('[data-view]',b => {
    if (state.view === b.dataset.view && ['sideActivityBtn','sideSettingsBtn'].includes(b.id)) {
      const wrap = b.id === 'sideActivityBtn' ? $('activitySubWrap') : $('settingsSubWrap');
      b.setAttribute('aria-expanded',String(wrap.classList.toggle('open'))); return;
    }
    setView(b.dataset.view);
  });
  bind('[data-jump]',b => setView(b.dataset.jump)); on('sideMcpBtn',() => setView('mcp'));
  bind('#activitySubNav button',b => {
    state.filter = b.dataset.subFilter; all('#activitySubNav button').forEach(x => x.classList.toggle('cur',x === b));
    setView('activity'); text('crumbTitle',b.querySelector('span').textContent); renderTopics();
  });
  bind('#settingsSubNav button',b => {
    text('crumbTitle',b.textContent); all('#settingsSubNav button').forEach(x => x.classList.toggle('cur',x === b));
    all('.set-panel').forEach(p => p.hidden = p.dataset.panel !== b.dataset.setTab);
  });
  ['sideToggleA','sideToggleB'].forEach(id => on(id,() => updateSettings('ui',{navigation:document.body.classList.contains('side-nav') ? 'top' : 'side'})));
  on('themeBtn',() => updateSettings('ui',{theme:document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark'}));
  ['sideBrand','topBrand'].forEach(id => on(id,ringBells));
}

// 总览监听、模式选择和健康探测。
function bindOverview() {
  $('approvalList').addEventListener('click',e => {
    const button=e.target.closest('[data-approval]'); if(!button) return;
    const allow=button.dataset.allow==='true';
    mutate(`approvals/${pathID(button.dataset.approval)}`,'POST',{allow},['overview'],allow?'已批准发送':'已拒绝发送');
  });
  on('modeField',e => {
    if (!state.overview) return;
    openPopover(e.currentTarget,[{value:'full',label:'完整模式',sub:'监听 + MCP'},{value:'mcp-only',label:'仅发起 (MCP)',sub:'不抢占长连接'}],state.overview.mode,
      mode => mutate('listen','POST',{mode},['overview','settings'],'运行模式已保存'));
  });
  on('runnerField',e => openPopover(e.currentTarget,[{value:'t3',label:'T3 Code',sub:'本地执行后端'},{value:'acp',label:'ACP',disabled:true},{value:'cli',label:'CLI',disabled:true}],'t3',() => setView('settings')));
  const listen = () => {
    const o = state.overview;
    if (!o) return;
    const patch = o.mode === 'mcp-only' ? {mode:'full',listening:true} : {listening:!o.listening};
    mutate('listen','POST',patch,['overview','settings'],'监听设置已保存');
  };
  ['feishuSwitch','traySwitch','topListenBtn'].forEach(id => on(id,listen));
  on('refreshBtn',async () => {
    $('refreshBtn').classList.add('spin');
    if (await mutate('health/recheck','POST',{},['overview','feishu','mcp'],'已重新探测服务状态')) { flashRow('rowFeishu'); flashRow('rowT3'); }
    $('refreshBtn').classList.remove('spin');
  });
  on('openFeishuModalFromOv',() => setView('settings'));
}

// 话题列表与表格、搜索与排序、消息展开与单话题操作。
function openTopic(id) {
  state.expandedTopicId = id; state.messages = []; state.topicMode = 'list';
  select('#topicViewSeg button','list','tmode'); loadMessages();
}
function topicEvent(e) {
  const b = e.target.closest('button');
  if (b?.dataset.sort) {
    const key = b.dataset.sort; state.sortDir = state.sortKey === key ? -state.sortDir : -1; state.sortKey = key; renderTopics(); return;
  }
  if (b?.dataset.tblOpen) return openTopic(b.dataset.tblOpen);
  if (b?.dataset.actCopy !== undefined) return copy(b.dataset.actCopy);
  if (b?.dataset.actFeishu !== undefined) {
    if (b.dataset.actFeishu) window.open(`https://applink.feishu.cn/client/message/link?messageId=${pathID(b.dataset.actFeishu)}`,'_blank','noopener');
    else showToast('该话题没有飞书消息 ID');
    return;
  }
  const id = b?.dataset.actReset || b?.dataset.actPause;
  if (id) {
    const action = b.dataset.actReset ? 'reset-turns' : 'pause';
    mutate(`topics/${pathID(id)}/${action}`,'POST',{},['topics','overview'],'话题状态已更新').then(ok => { if(ok) loadMessages(); }); return;
  }
  const row = e.target.closest('[data-toggle-topic]');
  if (!row) return;
  if (row.dataset.inOv === 'true') { state.filter = 'all'; state.groupFilter = 'all'; state.search = ''; $('topicSearch').value = ''; text('groupFilterVal','全部群组'); setView('activity'); }
  else if (state.expandedTopicId === row.dataset.toggleTopic) { state.expandedTopicId = null; renderTopics(); return; }
  openTopic(row.dataset.toggleTopic);
}
function bindTopics() {
  on('groupFilterField',e => {
    const groups = new Map(list(state.topics).map(t => [t.chat_id,t.chat_name || t.chat_id]));
    list(state.feishu?.allowed_groups).forEach(g => groups.set(g.id,g.name));
    const opts = [{value:'all',label:'全部群组'},...Array.from(groups,([value,label]) => ({value,label}))];
    openPopover(e.currentTarget,opts,state.groupFilter,v => { state.groupFilter = v; text('groupFilterVal',opts.find(o => o.value === v).label); renderTopics(); },true);
  });
  bind('#topicViewSeg button',b => { state.topicMode = b.dataset.tmode; select('#topicViewSeg button',state.topicMode,'tmode'); renderTopics(); });
  $('topicSearch').addEventListener('input',e => { state.search = e.target.value; renderTopics(); });
  ['overviewTopics','activityListWrap','activityTableWrap'].forEach(id => $(id).addEventListener('click',topicEvent));
}

// 凭证弹窗永远从空密码开始；未填新密钥不提交该字段。
function editCredentials() {
  if (!state.feishu) return;
  $('fmAppId').value = state.feishu.app_id || ''; $('fmBotName').value = state.feishu.bot_name || '';
  $('fmSecret').value = ''; $('fmSecret').placeholder = state.feishu.has_secret ? '已配置，留空不修改' : '请输入 App Secret';
  $('fmPrompt').value = state.settings?.guard?.system_prompt || '';
  openModal('feishuModal');
}
async function saveCredentials() {
  const body = {app_id:value('fmAppId'),bot_name:value('fmBotName')};
  if (value('fmSecret')) body.app_secret = value('fmSecret');
  if (!body.app_id) return showToast('请填写 App ID');
  if (!await mutate('feishu/credentials','PUT',body,['feishu','settings','overview'],null,true)) return;
  $('fmSecret').value = '';
  if ($('fmPrompt').value !== state.settings?.guard?.system_prompt && !await updateSettings('guard',{system_prompt:$('fmPrompt').value})) return;
  closeModal('feishuModal'); flashRow('feishuAppRow'); showToast('飞书应用凭证已保存');
}
function editMember(member = {}) {
  state.memberId = member.id ?? null;
  text('mmTitle',state.memberId ? '编辑团队成员' : '添加团队成员');
  $('mmName').value = member.name || ''; $('mmAlias').value = list(member.aliases).join(' / ');
  $('mmBot').value = member.bot_name || ''; $('mmBotId').value = member.bot_open_id || ''; $('mmDev').value = member.user_open_id || '';
  openModal('memberModal');
}
async function saveMember() {
  if (!value('mmName')) return showToast('请填写同事姓名');
  const body = {name:value('mmName'),aliases:value('mmAlias').split(/[/,，、]/).map(x => x.trim()).filter(Boolean),bot_name:value('mmBot'),bot_open_id:value('mmBotId'),user_open_id:value('mmDev')};
  if (state.memberId) body.id = state.memberId;
  if (await mutate('feishu/team','POST',body,['feishu','settings'],'成员已保存')) closeModal('memberModal');
}
// 导入导出只保留允许共享的字段，未知字段及凭证不会被复制或上传。
function teamConfig(data) {
  return {allowed_groups:list(data.allowed_groups).map(({id,name,enabled}) => ({id,name,enabled})),colleagues:list(data.colleagues).map(({id,name,aliases,bot_open_id,user_open_id,bot_name}) => ({id,name,aliases,bot_open_id,user_open_id,bot_name}))};
}
async function exportTeam() {
  try {
    const f = await request('feishu/team/export','GET',undefined,true);
    const blob = new Blob([JSON.stringify(teamConfig(f),null,2)],{type:'application/json'});
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a'); link.href=url;link.download='kitchen-pass-team.json';link.click();
    setTimeout(()=>URL.revokeObjectURL(url),1000);showToast('已生成脱敏 JSON 文件');
  } catch (error) { showToast(`导出失败：${error.message}`); }
}
function bindFeishu() {
  on('editFeishuBtn',editCredentials); on('fmSaveBtn',saveCredentials);
  const test = () => mutate('feishu/test','POST',{},['feishu','overview'],'飞书连接测试成功',true);
  on('testFeishuBtn',test); on('fmTestBtn',() => { if (value('fmSecret') || value('fmAppId') !== state.feishu?.app_id) return showToast('请先保存凭证再测试'); test(); });
  $('groupList').addEventListener('click',e => {
    const b = e.target.closest('[data-gsw]'); if(!b) return;
    mutate(`feishu/groups/${pathID(b.dataset.gsw)}`,'PUT',{enabled:b.getAttribute('aria-checked') !== 'true'},['feishu','settings','overview'],'群白名单已更新');
  });
  bind('#teamViewSeg button',b => { state.teamMode = b.dataset.mmode; select('#teamViewSeg button',state.teamMode,'mmode'); renderFeishu(); });
  on('addMemberBtn',() => editMember()); on('mmSaveBtn',saveMember); on('exportTeamBtn',exportTeam);
  ['teamListWrap','teamTableWrap'].forEach(id => $(id).addEventListener('click',e => {
    const b = e.target.closest('button'); if(!b) return;
    if (b.dataset.editMember) editMember(list(state.feishu?.colleagues).find(m => m.id === b.dataset.editMember));
    if (b.dataset.deleteMember && confirm('确定删除该团队成员？')) mutate(`feishu/team/${pathID(b.dataset.deleteMember)}`,'DELETE',undefined,['feishu','settings'],'成员已删除');
  }));
  on('syncTeamBtn',() => mutate('feishu/team/sync','POST',{},['feishu','settings'],'团队同步完成'));
  on('importTeamBtn',() => $('teamImportFile').click());
  $('teamImportFile').addEventListener('change',async e => {
    const file = e.target.files[0]; if (!file) return;
    try {
      const data = JSON.parse(await file.text());
      if (!Array.isArray(data.allowed_groups) || !Array.isArray(data.colleagues)) throw new Error('无效团队配置');
      await mutate('feishu/team/import','POST',teamConfig(data),['feishu','settings'],'团队配置已导入',true);
    }
    catch { showToast('导入失败：无效 JSON 文件'); } finally { e.target.value = ''; }
  });
}

// MCP 地址和配置，端口非法时不发送写请求。
function bindMcp() {
  ['copyMcpQuickBtn','copyMcpUrlBtn','trayCopy'].forEach(id => on(id,() => copy(state.mcp?.url || state.overview?.mcp_url)));
  on('copyMcpJsonBtn',() => { if(state.mcp?.url) copy(JSON.stringify({mcpServers:{'kitchen-pass':{url:state.mcp.url}}},null,2)); });
  bind('#mcpBindSeg button',b => { if(state.mcp) mutate('mcp/config','PUT',{bind:b.dataset.bind === 'lan' ? '0.0.0.0' : '127.0.0.1',port:state.mcp.port},['mcp','overview','settings'],'MCP 监听配置已更新'); });
  $('mcpPort').addEventListener('change',async () => {
    const port = Number(value('mcpPort'));
    if (!Number.isInteger(port) || port < 1 || port > 65535) { showToast('端口必须为 1–65535'); renderMcp(); return; }
    if (!state.mcp || port === state.mcp.port) return;
    try {
      const result = await request('mcp/config','PUT',{bind:state.mcp.bind,port});
      if (result?.rebound) location.replace(`http://127.0.0.1:${port}/`);
      else { await Promise.all([refresh.mcp(),refresh.overview(),refresh.settings()]); showToast('MCP 端口已更新'); }
    } catch (error) { showToast(`端口更新失败：${error.message}`); renderMcp(); }
  });
}

// 配置项按嵌套字段提交；失败恢复持久值。
function bindSettings() {
  const segments = [['themeSeg','th','ui','theme'],['navSeg','nav','ui','navigation'],['maxTurnsSeg','turns','guard','max_bot_turns',Number],['timeoutSeg','m','guard','timeout_seconds',v => Number(v)*60]];
  segments.forEach(([id,key,section,field,convert = String]) => bind(`#${id} button`,b => updateSettings(section,{[field]:convert(b.dataset[key])})));
  const switches = [['swAuto','ui','auto_start'],['swMotion','ui','reduce_motion'],['swNotify','ui','notifications'],['swQuit','ui','check_before_quit'],['swCheck','update','auto_check'],['swDownload','update','auto_download'],['swRestart','update','auto_restart']];
  switches.forEach(([id,section,field]) => on(id,() => updateSettings(section,{[field]:$(id).getAttribute('aria-checked') !== 'true'})));
  const inputs = [['runnerPort','runner','t3_port'],['guardPrompt','guard','system_prompt'],['mirrorPrefix','update','mirror_prefix'],['feedURL','update','custom_feed_url']];
  inputs.forEach(([id,section,field]) => $(id).addEventListener('change',async () => {
    let val = $(id).value;
    if (id === 'runnerPort') {
      val = Number(val); if(!Number.isInteger(val) || val < 0 || val > 65535) { showToast('端口必须留空或为 1–65535'); renderSettings(); return; }
    }
    if (!await updateSettings(section,{[field]:val})) renderSettings();
  }));
  on('updateCheck',() => mutate('update/check','POST',{},['update'],null));
  on('updateDownload',() => mutate('update/download','POST',{},['update'],null));
  on('updateRelease',() => { const url=state.update?.url; if(url && new URL(url).protocol==='https:') window.open(url,'_blank','noopener'); });
  on('updateApply',() => { mutate('update/apply','POST',{force:false},['update'],null); });
  on('updateDismiss',() => mutate('update/dismiss','POST',{},['update'],null));
  on('updatePill',() => { setView('settings'); all('.set-panel').forEach(p => p.hidden = p.dataset.panel !== 'update'); text('crumbTitle','自动更新'); });
}

// 优雅退出仅在真实 409 响应时展示冲突确认。
async function quit(query = '') {
  try { await request(`app/quit${query}`,'POST',{}); closeModal('quitModal'); }
  catch (error) {
    if(error.status !== 409) return showToast(`退出失败：${error.message}`);
    const active = list(error.details?.active || error.details?.topics);
    text('qmTitle','当前有协作任务正在进行');
    text('quitDetails',`${active.map(t => t.topic_title || t).join('、') || '有活跃话题正在处理'}。立即退出将中断任务。`); openModal('quitModal');
  }
}
function bindDialogs() {
  const tray = $('trayPop');
  on('trayBtn',e => { e.stopPropagation(); closePopover(); tray.hidden = !tray.hidden; });
  on('trayClose',() => tray.hidden = true); on('trayQuit',() => { tray.hidden = true; quit(); });
  on('qmDrain',() => quit('?drain=1')); on('qmForce',() => quit('?force=1'));
  bind('[data-close-modal]',b => closeModal(b.dataset.closeModal));
  all('.modal').forEach(m => m.addEventListener('click',e => { if(e.target === m) closeModal(m.id); }));
  document.addEventListener('click',e => {
    if (!$('popover').hidden && !$('popover').contains(e.target) && activePopAnchor && !activePopAnchor.contains(e.target)) closePopover();
    if (!tray.hidden && !tray.contains(e.target) && !$('trayBtn').contains(e.target)) tray.hidden = true;
  });
  document.addEventListener('keydown',e => { if(e.key === 'Escape') { closePopover(); tray.hidden = true; ['feishuModal','memberModal','quitModal'].forEach(closeModal); } });
  window.addEventListener('resize',updateSegThumb);
}

bindNavigation(); bindOverview(); bindTopics(); bindFeishu(); bindMcp(); bindSettings(); bindDialogs();
Object.values(refresh).forEach(fn => fn()); connectEvents();
requestAnimationFrame(updateSegThumb);

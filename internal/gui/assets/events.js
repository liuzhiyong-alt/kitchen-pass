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
      const key = b.id === 'sideActivityBtn' ? 'activity' : 'settings';
      setSubOpen(key,!$(`${key}SubWrap`).classList.contains('open')); return;
    }
    setView(b.dataset.view);
  });
  bind('[data-jump]',b => { if (b.dataset.jump === 'activity') resetTopicFilters(); setView(b.dataset.jump); if (b.dataset.jump === 'activity') renderTopics(); }); on('sideMcpBtn',() => setView('mcp'));
  bind('#activitySubNav button',b => {
    state.filter = b.dataset.subFilter; setView('activity'); renderTopics();
  });
  bind('#settingsSubNav button',b => { selectSettingsTab(b.dataset.setTab); setView('settings'); });
  $('settingsSection').addEventListener('change',e => selectSettingsTab(e.target.value));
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
  on('runnerField',e => openPopover(e.currentTarget,[{value:'t3',label:'T3 Code',sub:'本地执行后端'},{value:'acp',label:'ACP',sub:'即将支持',disabled:true},{value:'cli',label:'CLI',sub:'即将支持',disabled:true}],'t3',() => { selectSettingsTab('runner'); setView('settings'); },true));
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
  on('openFeishuModalFromOv',editCredentials);
  on('openRunnerSettingsFromOv',() => { selectSettingsTab('runner'); setView('settings'); });
  on('approvalPill',() => { setView('overview'); $('approvalList').scrollIntoView({block:'start'}); });
}

// 话题列表与表格、搜索与排序、消息展开与单话题操作。
// 从总览跳转时重置全部筛选，避免目标话题被隐藏。
function resetTopicFilters() {
  state.filter = 'all'; state.groupFilter = 'all'; state.search = ''; $('topicSearch').value = ''; text('groupFilterVal','全部群组'); syncTopicNavigation();
}
function openTopic(id) {
  state.expandedTopicId = id; state.messages = []; state.topicMode = 'list';
  select('#topicViewSeg button','list','tmode'); loadMessages();
  requestAnimationFrame(() => {
    const row = all('#activityListWrap [data-toggle-topic]').find(r => r.dataset.toggleTopic === id);
    row?.scrollIntoView({block:'nearest'}); row?.focus({preventScroll:true});
  });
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
  if (row.dataset.inOv === 'true') { resetTopicFilters(); setView('activity'); }
  else if (state.expandedTopicId === row.dataset.toggleTopic) { state.expandedTopicId = null; renderTopics(); return; }
  openTopic(row.dataset.toggleTopic);
}
function bindTopics() {
  on('groupFilterField',e => {
    const groups = new Map(list(state.topics).map(t => [t.chat_id,t.chat_name || t.chat_id]));
    list(state.feishu?.allowed_groups).forEach(g => groups.set(g.id,g.name));
    const count = id => list(state.topics).filter(t => t.chat_id === id).length;
    const opts = [{value:'all',label:'全部群组',sub:`${list(state.topics).length} 条`},...Array.from(groups,([value,label]) => ({value,label,sub:`${count(value)} 条`}))];
    openPopover(e.currentTarget,opts,state.groupFilter,v => { state.groupFilter = v; text('groupFilterVal',opts.find(o => o.value === v).label); renderTopics(); },true);
  });
  bind('#topicViewSeg button',b => { state.topicMode = b.dataset.tmode; select('#topicViewSeg button',state.topicMode,'tmode'); renderTopics(); });
  $('topicSearch').addEventListener('input',e => { state.search = e.target.value; renderTopics(); });
  ['overviewTopics','activityListWrap','activityTableWrap'].forEach(id => {
    $(id).addEventListener('click',topicEvent);
    $(id).addEventListener('keydown',e => { if (e.target.matches('[data-toggle-topic]') && ['Enter',' '].includes(e.key)) { e.preventDefault(); topicEvent(e); } });
  });
}

// 凭证弹窗只以最新读取成功的配置为基准，不允许陈旧配置覆盖当前值。
let credentialBaseline = '';
function credentialsAreCurrent() { return ['feishu','settings'].every(k => state.resources[k]?.phase === 'ready'); }
function credentialSnapshot() { return JSON.stringify([state.feishu?.app_id,state.feishu?.bot_name,state.feishu?.has_secret,state.settings?.guard?.system_prompt]); }
function editCredentials(event) {
  if (!credentialsAreCurrent()) return showToast('飞书或指令配置尚未读取成功，请刷新后再试');
  credentialBaseline = credentialSnapshot();
  $('fmAppId').value = state.feishu.app_id || ''; $('fmBotName').value = state.feishu.bot_name || '';
  $('fmSecret').value = ''; $('fmSecret').placeholder = state.feishu.has_secret ? '已配置，留空不修改' : '请输入 App Secret';
  $('fmPrompt').value = state.settings?.guard?.system_prompt || '';
  text('fmTestHint','测试使用已保存的凭证。修改凭证后先保存，再测试连接。');
  openModal('feishuModal',event?.currentTarget);
}
async function saveCredentials() {
  // 弹窗打开后若发生读取失败或其他配置变更，必须重新读取并确认草稿。
  if (!credentialsAreCurrent() || credentialBaseline !== credentialSnapshot()) {
    text('fmTestHint','配置可能已变化或读取失败，请关闭弹窗、刷新并重新编辑后再保存。'); return;
  }
  const body = {app_id:value('fmAppId'),bot_name:value('fmBotName')};
  if (value('fmSecret')) body.app_secret = value('fmSecret');
  if (!body.app_id) return showToast('请填写 App ID');
  const prompt = $('fmPrompt').value, originalPrompt = state.settings?.guard?.system_prompt;
  if (!await mutate('feishu/credentials','PUT',body,['feishu','settings','overview'],null,true)) return;
  $('fmSecret').value = '';
  if (!credentialsAreCurrent()) {
    state.saveStatus = '应用凭证已提交，但配置刷新失败；只读协作指令未提交。请刷新后重新编辑。';
    text('fmTestHint',state.saveStatus); renderResourceStatus(); showToast(state.saveStatus); return;
  }
  credentialBaseline = credentialSnapshot();
  const credentialWarning = state.saveStatus;
  // 用户未编辑指令时不重复写入；编辑期间指令被其他操作改变则保留新值。
  if (prompt !== originalPrompt && state.settings?.guard?.system_prompt !== originalPrompt) {
    state.saveStatus = '应用凭证已保存，但只读协作指令已变化，未覆盖。请刷新后重新编辑。';
    credentialBaseline = ''; text('fmTestHint',state.saveStatus); renderResourceStatus(); showToast(state.saveStatus); return;
  }
  if (prompt !== originalPrompt && !await updateSettings('guard',{system_prompt:prompt})) {
    state.saveStatus = '应用凭证已保存生效，但只读协作指令保存失败；请重试保存指令。';
    text('fmTestHint',state.saveStatus); renderResourceStatus(); showToast(state.saveStatus); return;
  }
  closeModal('feishuModal'); flashRow('feishuAppRow');
  if (credentialWarning && !state.saveStatus) { state.saveStatus = credentialWarning; renderResourceStatus(); }
  if (!state.saveStatus) showToast('飞书应用凭证已保存，可测试连接');
}
function editMember(member = {},anchor) {
  state.memberId = member.id ?? null;
  text('mmTitle',state.memberId ? '编辑团队成员' : '添加团队成员');
  $('mmName').value = member.name || ''; $('mmAlias').value = list(member.aliases).join(' / ');
  $('mmBot').value = member.bot_name || ''; $('mmBotId').value = member.bot_open_id || ''; $('mmDev').value = member.user_open_id || '';
  openModal('memberModal',anchor);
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
// 比较 ID 对应的完整共享字段，预览新增、替换和移除项。
function describeTeamChanges(previous,next) {
  return [['群白名单','allowed_groups'],['团队通讯录','colleagues']].map(([label,key]) => {
    const before = new Map(previous[key].map(x => [x.id,x]));
    const after = new Map(next[key].map(x => [x.id,x]));
    const added = next[key].filter(x => !before.has(x.id));
    const replaced = next[key].filter(x => before.has(x.id) && JSON.stringify(x) !== JSON.stringify(before.get(x.id)));
    const removed = previous[key].filter(x => !after.has(x.id));
    const names = xs => xs.map(x => `${x.name} (${x.id})`).join('、') || '无';
    return `${label}（${before.size} → ${after.size}）\n新增 ${added.length}：${names(added)}\n替换 ${replaced.length}：${names(replaced)}\n移除 ${removed.length}：${names(removed)}`;
  }).join('\n\n');
}
// 确认之前只展示预览，不发出写请求。
let confirmedAction = null, confirmationVersion = 0;
// 异步预检期间取消或重新打开弹窗，都令旧授权失效。
function invalidateConfirmation() { confirmationVersion++; confirmedAction = null; }
function confirmOperation(title,details,label,action,anchor) {
  invalidateConfirmation();
  text('confirmTitle',title); text('confirmDetails',details); text('confirmAction',label);
  $('confirmAction').disabled = false;
  confirmedAction = action; openModal('confirmModal',anchor);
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
  on('testFeishuBtn',test); on('fmTestBtn',() => { if (value('fmSecret') || value('fmAppId') !== state.feishu?.app_id || !state.feishu?.has_secret) { text('fmTestHint','草稿未保存，无法测试。请先保存，再使用“测试连接”。'); return; } test(); });
  $('groupList').addEventListener('click',e => {
    const b = e.target.closest('[data-gsw]'); if(!b) return;
    mutate(`feishu/groups/${pathID(b.dataset.gsw)}`,'PUT',{enabled:b.getAttribute('aria-checked') !== 'true'},['feishu','settings','overview'],'群白名单已更新');
  });
  bind('#teamViewSeg button',b => { state.teamMode = b.dataset.mmode; select('#teamViewSeg button',state.teamMode,'mmode'); renderFeishu(); });
  on('addMemberBtn',e => editMember({},e.currentTarget)); on('mmSaveBtn',saveMember); on('exportTeamBtn',exportTeam);
  ['teamListWrap','teamTableWrap'].forEach(id => $(id).addEventListener('click',e => {
    const b = e.target.closest('button'); if(!b) return;
    if (b.dataset.editMember) editMember(list(state.feishu?.colleagues).find(m => m.id === b.dataset.editMember),b);
    if (b.dataset.deleteMember) {
      const member = list(state.feishu?.colleagues).find(m => m.id === b.dataset.deleteMember);
      if (!member) return;
      confirmOperation('删除团队成员',`确定删除「${member.name}」？该成员的团队映射将被移除。`,'确认删除',() => mutate(`feishu/team/${pathID(member.id)}`,'DELETE',undefined,['feishu','settings'],'成员已删除'),b);
    }
  }));
  on('syncTeamBtn',() => mutate('feishu/team/sync','POST',{},['feishu','settings'],'团队同步完成'));
  on('importTeamBtn',() => $('teamImportFile').click());
  $('teamImportFile').addEventListener('change',async e => {
    const file = e.target.files[0]; if (!file) return;
    try {
      const data = JSON.parse(await file.text());
      if (!Array.isArray(data.allowed_groups) || !Array.isArray(data.colleagues)) throw new Error('无效团队配置');
      const next = teamConfig(data);
      for (const entries of [next.allowed_groups,next.colleagues]) {
        if (entries.some(x => typeof x.id !== 'string' || !x.id || typeof x.name !== 'string' || !x.name) || new Set(entries.map(x => x.id)).size !== entries.length) throw new Error('成员或群 ID 无效或重复');
      }
      if (!await refresh.feishu()) return showToast('无法读取当前团队配置，请稍后重试导入');
      const previous = teamConfig(state.feishu);
      const detail = `导入会整体替换群白名单和团队通讯录。\n\n${describeTeamChanges(previous,next)}\n\n确认后保存；取消不会更改配置。`;
      confirmOperation('预览团队导入',detail,'确认覆盖导入',async isCurrent => {
        const refreshed = await refresh.feishu();
        if (!isCurrent()) return false;
        if (!refreshed || JSON.stringify(teamConfig(state.feishu)) !== JSON.stringify(previous)) { showToast('团队配置已变化或读取失败，请重新导入预览'); closeModal('confirmModal'); return false; }
        return mutate('feishu/team/import','POST',next,['feishu','settings'],'团队配置已导入',true);
      },$('importTeamBtn'));
    }
    catch { showToast('导入失败：无效 JSON 文件'); } finally { e.target.value = ''; }
  });
}

// MCP 地址和配置，端口非法时不发送写请求。
function bindMcp() {
  ['copyMcpQuickBtn','copyMcpUrlBtn','trayCopy'].forEach(id => on(id,() => copy(state.mcp?.url || state.overview?.mcp_url)));
  on('copyMcpJsonBtn',() => { if(state.mcp?.url) copy(JSON.stringify({mcpServers:{'kitchen-pass':{url:state.mcp.url}}},null,2)); });
  bind('#mcpBindSeg button',b => { if(state.mcp && b.dataset.bind === 'local') mutate('mcp/config','PUT',{bind:'127.0.0.1',port:state.mcp.port},['mcp','overview','settings'],'MCP 监听配置已更新'); });
  $('mcpPort').addEventListener('change',async () => {
    const port = Number(value('mcpPort'));
    if (!Number.isInteger(port) || port < 1 || port > 65535) { showToast('端口必须为 1–65535，已恢复保存值'); inputValue('mcpPort',state.mcp?.port,true); return; }
    if (!state.mcp || port === state.mcp.port) return;
    if (changing) { inputValue('mcpPort',state.mcp.port,true); return; }
    setChanging(true);
    try {
      const result = await request('mcp/config','PUT',{bind:'127.0.0.1',port});
      if (result?.rebound) location.replace(`http://127.0.0.1:${port}/`);
      else { const results = await Promise.all([refresh.mcp(),refresh.overview(),refresh.settings()]); showToast(results.includes(false) ? 'MCP 端口已提交，但刷新失败' : 'MCP 端口已更新'); }
    } catch (error) { showToast(`端口更新失败：${error.message}`); inputValue('mcpPort',state.mcp.port,true); }
    finally { setChanging(false); }
  });
}

// 配置项按嵌套字段提交；失败恢复持久值。
function bindSettings() {
  const segments = [['themeSeg','th','ui','theme'],['navSeg','nav','ui','navigation'],['maxTurnsSeg','turns','guard','max_bot_turns',Number],['timeoutSeg','m','guard','timeout_seconds',v => Number(v)*60]];
  segments.forEach(([id,key,section,field,convert = String]) => bind(`#${id} button`,b => updateSettings(section,{[field]:convert(b.dataset[key])})));
  const switches = [['swAuto','ui','auto_start'],['swMotion','ui','reduce_motion'],['swNotify','ui','notifications'],['swQuit','ui','check_before_quit'],['swCheck','update','auto_check'],['swDownload','update','auto_download']];
  switches.forEach(([id,section,field]) => on(id,() => updateSettings(section,{[field]:$(id).getAttribute('aria-checked') !== 'true'})));
  const inputs = [['runnerPort','runner','t3_port'],['guardPrompt','guard','system_prompt'],['mirrorPrefix','update','mirror_prefix'],['feedURL','update','custom_feed_url']];
  inputs.forEach(([id,section,field]) => $(id).addEventListener('change',async () => {
    let val = $(id).value;
    if (id === 'runnerPort') {
      val = Number(val); if(!Number.isInteger(val) || val < 0 || val > 65535) { showToast('端口必须留空或为 1–65535，已恢复保存值'); inputValue(id,state.settings?.[section]?.[field] || '',true); return; }
    }
    if (!await updateSettings(section,{[field]:val})) inputValue(id,state.settings?.[section]?.[field] ?? '',true);
  }));
  on('updateCheck',() => mutate('update/check','POST',{},['update'],null));
  on('updateDownload',() => mutate('update/download','POST',{},['update'],null));
  on('updateRelease',() => { const url=state.update?.url; if(url && new URL(url).protocol==='https:') window.open(url,'_blank','noopener'); });
  on('updateApply',() => { mutate('update/apply','POST',{force:false},['update'],null); });
  on('updateDismiss',() => mutate('update/dismiss','POST',{},['update'],null));
  on('updatePill',() => { selectSettingsTab('update'); setView('settings'); });
}

// 优雅退出仅在真实 409 响应时展示冲突确认。
async function quit(query = '') {
  try { await request(`app/quit${query}`,'POST',{}); closeModal('quitModal'); }
  catch (error) {
    if(error.status !== 409) return showToast(`退出失败：${error.message}`);
    const active = list(error.details?.active || error.details?.topics);
    text('qmTitle',`当前有 ${active.length || state.overview?.active || '若干'} 个协作任务正在进行`);
    text('quitDetails',`${active.map(t => `${t.topic_title || t}（${statusLabels[t.status]?.[1] || '阶段不可用'}）`).join('、') || '有活跃话题正在处理，详情不可用'}。立即退出将中断任务。`); openModal('quitModal');
  }
}
function bindDialogs() {
  const tray = $('trayPop');
  on('trayBtn',e => { e.stopPropagation(); closePopover(); if (tray.hidden) openModal('trayPop',e.currentTarget); else closeModal('trayPop'); });
  on('trayClose',() => closeModal('trayPop')); on('trayQuit',() => { closeModal('trayPop'); quit(); });
  on('qmDrain',() => quit('?drain=1')); on('qmForce',() => quit('?force=1'));
  on('confirmAction',async () => {
    const action = confirmedAction, version = confirmationVersion;
    if (!action || changing) return;
    const isCurrent = () => version === confirmationVersion && !$('confirmModal').hidden;
    confirmedAction = null; $('confirmAction').disabled = true;
    const ok = await action(isCurrent);
    if (!isCurrent()) return;
    if (ok) closeModal('confirmModal');
    else { confirmedAction = action; $('confirmAction').disabled = false; }
  });
  bind('[data-close-modal]',b => closeModal(b.dataset.closeModal));
  all('.modal').forEach(m => m.addEventListener('click',e => { if(e.target === m) closeModal(m.id); }));
  document.addEventListener('click',e => {
    if (!$('popover').hidden && !$('popover').contains(e.target) && activePopAnchor && !activePopAnchor.contains(e.target)) closePopover(false);
    if (!tray.hidden && !tray.contains(e.target) && !$('trayBtn').contains(e.target)) closeModal('trayPop');
  });
  document.addEventListener('keydown',e => { if (e.key === 'Escape' && activePopAnchor) { e.preventDefault(); closePopover(); } else handleDialogKey(e); });
  window.addEventListener('resize',updateSegThumb);
}

// 初始化段控件可访问语义，随后渲染函数负责同步选中状态。
function initSegments() {
  const labels = {topicViewSeg:'话题视图',teamViewSeg:'通讯录视图',mcpBindSeg:'MCP 监听范围',maxTurnsSeg:'最大自动轮次',timeoutSeg:'查证超时',themeSeg:'外观',navSeg:'导航布局'};
  all('.segs').forEach(group => {
    group.setAttribute('role','group'); group.setAttribute('aria-label',labels[group.id] || '默认执行引擎');
    group.querySelectorAll('button').forEach(b => b.setAttribute('aria-pressed',String(b.classList.contains('on'))));
  });
  syncTopicNavigation(); selectSettingsTab(state.settingsTab); setView(state.view);
}
bindNavigation(); bindOverview(); bindTopics(); bindFeishu(); bindMcp(); bindSettings(); bindDialogs(); initSegments();
Object.values(refresh).forEach(fn => fn()); connectEvents();
requestAnimationFrame(updateSegThumb);

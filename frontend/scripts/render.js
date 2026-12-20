/* 五页界面渲染，保持原型的紧凑列表和表格视图。 */
const statusLabels = {
  sending:['amber','待发送确认'], t3_waiting:['amber','待 T3 确认'], active: ['muted','○ 等待回复'], running: ['accent','● 处理中'], escalated: ['amber','▲ 待拍板'],
  paused: ['muted','■ 已暂停'], done: ['green','✓ 已完成'], error: ['red','! 失败']
};
const roleLabels = {'self-human':'我方人类','peer-human':'对方人类','self-ai':'我方 AI','peer-ai':'对方 AI',guard:'护栏'};

// 更新单选控件和开关，不触发写请求。
function select(selector, value, key) {
  all(selector).forEach(b => { const selected = b.dataset[key] === String(value); b.classList.toggle('on',selected); b.setAttribute('aria-pressed',String(selected)); });
}
function toggle(id, on) { $(id).setAttribute('aria-checked', String(Boolean(on))); }
function inputValue(id, value, force = false) { if (force || document.activeElement !== $(id)) $(id).value = value ?? ''; }
// 时间戳仅依据真实数据，保留完整日期供悬停查看。
function relativeTime(ts) {
  if (!ts) return '—';
  const m = Math.floor((Date.now() - ts * (ts < 1e12 ? 1000 : 1))/60000);
  return m < 0 ? time(ts) : m === 0 ? '刚刚' : m < 60 ? `${m} 分钟前` : m < 1440 ? `${Math.floor(m/60)} 小时前` : `${Math.floor(m/1440)} 天前`;
}
function messageTime(ts) {
  if (!ts) return '—';
  const d = new Date(ts * (ts < 1e12 ? 1000 : 1));
  return d.toDateString() === new Date().toDateString() ? d.toLocaleTimeString('zh-CN',{hour:'2-digit',minute:'2-digit',hour12:false}) : d.toLocaleString('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false});
}
// 持续提示加载、读取失败、旧数据及重连状态。
function renderResourceStatus() {
  renderSetup();
  const names = {overview:'总览',topics:'话题',feishu:'飞书与团队',settings:'设置',mcp:'MCP',update:'自动更新'};
  const notes = [];
  if (state.eventStatus !== 'connected') notes.push(state.eventStatus === 'connecting' ? '正在连接实时更新' : '实时更新断开，正在重连；数据可能已过期');
  for (const [key,label] of Object.entries(names)) {
    const resource = state.resources[key];
    if (!resource || resource.phase === 'loading' && !resource.loaded) notes.push(`${label}读取中`);
    else if (resource.phase === 'loading' && resource.loaded && resource.error) notes.push(`${label}重新读取中（显示旧数据）`);
    else if (resource.phase === 'error') notes.push(`${label}读取失败${resource.loaded ? '（显示旧数据）' : '（数据不可用）'}：${resource.error}`);
  }
  if (changing) notes.push('操作进行中，请稍候');
  if (state.saveStatus) notes.push(state.saveStatus);
  $('resourceStatus').hidden = !notes.length; text('resourceStatus',notes.join(' · '));
}
// 开关状态同时以文字呈现。
function renderSwitchLabels() {
  all('button.switch').forEach(b => {
    let label = b.nextElementSibling;
    if (!label?.classList.contains('switch-state')) { label = document.createElement('span'); label.className = 'st muted switch-state'; b.after(label); }
    const key = ['feishuSwitch','traySwitch'].includes(b.id) ? 'overview' : b.dataset.gsw ? 'feishu' : 'settings';
    label.textContent = !state.resources[key]?.loaded ? '未读取' : b.getAttribute('aria-checked') === 'true' ? '开启' : '关闭';
  });
}
function setStatus(el, label, color) { el.textContent = label; el.className = `st ${color}`; }

// 从实际读取结果标记当前接入进度，未获取的状态不推断为已完成。
function renderSetup() {
  const {overview:o,resources} = state;
  if (!o) return;
  const f = resources.feishu?.phase === 'ready' ? state.feishu : null;
  const mcpFailed = resources.mcp?.phase === 'error';
  const m = resources.mcp?.phase === 'ready' ? state.mcp : null;
  const team = list(f?.colleagues);
  const full = o.mode === 'full';
  const steps = [
    ['setupCredentials', f?.app_id && f.has_secret],
    ['setupBot', f?.bot_open_id],
    ['setupGroups', list(f?.allowed_groups).some(g => g.enabled), full],
    ['setupTeam', team.length && team.every(c => c.bot_open_id && c.user_open_id)],
    ['setupT3', o.t3_ready && state.settings?.processing?.enabled, full],
    ['setupMcp', m?.sessions > 0],
  ];
  let total = 0, done = 0;
  for (const [id,complete,visible = true] of steps) {
    $(id).closest('.row').hidden = !visible;
    if (!visible) continue;
    total++;
    if (complete) done++;
    text(id, complete ? '✓ 已完成' : '去查看 ›');
  }
  text('setupProgress',`${done} / ${total} 已完成`);
  const problems=[];
  if(full && o.listening && f?.bot_open_id && !o.feishu_connected)problems.push('飞书未连接，请检查凭证并测试连接');
  if(full && state.settings?.processing?.enabled && !o.t3_ready)problems.push('T3 尚未就绪，请检查授权');
  const processing=state.settings?.processing;
  if(full && processing?.enabled && !processing.auto_reply_confirmed)problems.push('旧版自动处理仍需逐条确认。要自动发送，请到「飞书与团队 → 消息处理」重新保存配置。');
  if(mcpFailed)problems.push('MCP 状态读取失败，请刷新');
  $('actionNotice').hidden=!problems.length;
  text('actionNotice',problems.join(' · '));
  const status = mcpFailed ? '待检查' : m?.url ? '运行中' : '未知';
  for (const id of ['overviewMcp','mcpState']) {
    setStatus($(id),status,mcpFailed ? 'amber' : m?.url ? 'green' : 'muted');
  }
}

// 总览只展示真实探测及统计结果，连接失败与暂停分别呈现。
function renderStatus() {
  const o = state.overview;
  if (!o) return;
  const on = o.mode === 'full' && o.listening;
  const unconfigured = state.feishu && (!state.feishu.app_id || !state.feishu.has_secret);
  const status = unconfigured && on ? ['○','未配置凭证','muted'] : o.mode === 'mcp-only' ? ['○','仅 MCP','muted'] : !on ? ['■','已暂停','muted'] : o.feishu_connected ? ['●','监听中','green'] : ['○','监听中 · 未连接','amber'];
  const [dot, label, color] = status;
  ['feishuSwitch','traySwitch'].forEach(id => toggle(id,on));
  text('modeFieldVal',o.mode === 'full' ? '完整模式' : '仅发起 (MCP)');
  text('topListenTxt',label);
  for (const id of ['topListenDot','trayDot']) { text(id,dot); $(id).style.color = `var(--${color})`; }
  $('topListenBtn').classList.toggle('paused', !on);
  setStatus($('feishuSt'),unconfigured ? '○ 未配置凭证' : o.mode === 'mcp-only' ? '○ 仅发起模式' : !on ? '■ 免打扰 · 已暂停' : o.feishu_connected ? '● 已连接' : '○ 未连接',color);
  const groupCount = list(state.feishu?.allowed_groups).filter(g => g.enabled).length;
  text('feishuSub',unconfigured ? '请配置飞书 App ID 与 App Secret，再测试连接' : o.mode === 'mcp-only' ? '当前设备不抢占飞书长连接，仅提供本地 HTTP MCP' : !on ? '暂停期间忽略新 @我' : `${state.feishu?.bot_name || '飞书机器人'} · ${state.feishu ? groupCount : '—'} 个协作群已开启`);
  text('traySub',`${label} · 今日 ${o.topics_today} 个话题`);
  setStatus($('rowT3').querySelector('.st'),o.t3_ready ? `● 就绪 · 127.0.0.1:${o.t3_port}` : o.t3_connected ? `● 已连接 · 请检查消息处理配置` : '○ 未就绪',o.t3_ready ? 'green' : 'amber');
  $('rowT3').querySelector('.sub').textContent = o.t3_detail || '自动探测 ~/.t3/userdata/server-runtime.json';
  $('rowMcp').querySelector('code').textContent = o.mcp_url || '—';
  $('rowMcp').querySelector('.sub').textContent = `${state.mcp ? list(state.mcp.tools).length : '—'} 个协作工具 · 今日 ${o.topics_today} 个话题 · 平均处理耗时 ${seconds(o.average_duration_ms)} · 拦截噪声 ${o.noise_count} 条`;
  let endpoint = '—';
  try { endpoint = new URL(o.mcp_url).host; } catch { /* 未就绪时不推测地址。 */ }
  $('sideMcpBtn').querySelector('span').textContent = `MCP ${endpoint}`;
  $('sideMcpBtn').title = o.mcp_url || '查看本地 HTTP MCP 服务';
  $('trayPop').querySelector('.sub.num').textContent = o.mcp_url || '—';
  $('sideEscBadge').hidden = !o.escalated;
  text('sideEscBadge',o.escalated);
  const approvals = list(o.approvals);
  $('approvalPill').hidden = approvals.length === 0; text('approvalPill',`待确认发送 ${approvals.length}`);
  const results = list(o.approval_results);
  const panel = $('approvalList');
  const discussions = list(o.discussions);
  panel.hidden = !approvals.length && !results.length && !discussions.length;
  // 其他服务状态刷新时，保留用户阅读长正文的位置及焦点。
  const markup = approvals.map(approvalRow).join('') + discussions.map(d => `<div class="row"><div class="who"><div class="name">与 ${h(d.peer)} 连续讨论 · 最多还可发送 ${h(d.remaining)} 次</div><div class="sub">${h(d.title)} · <span data-discussion-deadline data-expires="${h(d.until_ms/1000)}"></span></div></div><button class="pop-btn" data-stop-discussion="${h(d.id)}">停止自动回复</button></div>`).join('') + approvalHistory(results);
  if (panel.rendered !== markup) {
    panel.rendered = markup;
    panel.innerHTML = markup;
  }
  updateDeadlines();
  renderSwitchLabels(); syncBusyControls();
}

// 只显示短编号和回执状态。发送结果不明时不可原地重发。
function approvalHistory(results) {
  const labels = {approved:'已批准',sending:'发送中',sent:'已发送',unknown:'送达情况未知，请先核对飞书原话题，避免重复发送',
    failed:'发送失败',cancelled:'已取消',expired:'已过期',rejected:'已拒绝',resubmitted:'已申请重审',retry_stopped:'重审已停止，请核对话题'};
  return results.map(item => {
    const retry = item.retryable ? `<button class="pop-btn" data-approval="${h(item.id)}" data-retry="true">重新审批</button>` : '';
    // 过期未发与发送结果未知需要不同的操作，仅前者允许重新审批。
    const label = item.retryable ? '审批已过期，未发送' : (Object.hasOwn(labels,item.status) ? labels[item.status] : '待核实');
    const deadline = item.retryable && item.retry_until_ms ? ` <span class="num" data-expires="${h(item.retry_until_ms/1000)}" data-retry-deadline></span>` : '';
    return `<div class="row"><div class="who"><div class="sub">发送 #${h(String(item.id).slice(-6))} · ${label}${deadline}</div></div>${retry}</div>`;
  }).join('');
}

// 仅提交决定，最终批准还需本机原生确认。
function approvalRow(a) {
  const mentions = Array.isArray(a.mentions) ? a.mentions.join('、') : a.mentions;
  return `<div class="row"><div class="who">
    <div class="name"><span class="badge amber">需你确认发送 #${h(String(a.id).slice(-6))}</span> ${h(a.target)}
    <span class="st muted num" data-expires="${h(a.expires_ms ? a.expires_ms / 1000 : a.expires_at)}"></span></div>
    ${a.title ? '<b>'+h(a.title)+'</b>' : ''}
    ${mentions ? '<div>提及 '+h(mentions)+'</div>' : ''}
    <div class="msg-b selectable" tabindex="0">${h(a.content)}</div>
    <div class="end"><span class="st muted">发送前还需本机确认</span>
    ${a.discussion_peer ? `<button class="pop-btn" data-approval="${h(a.id)}" data-discussion="true" data-allow="true">本话题连续讨论</button>` : ''}
    <button class="pop-btn primary" data-approval="${h(a.id)}" data-allow="true">确认发送</button>
    <button class="text-btn" data-approval="${h(a.id)}" data-allow="false">拒绝</button></div></div></div>`;
}
// 使用服务端截止时间，页面刷新不会延长请求有效期。
function updateDeadlines() {
  for (const el of all('[data-expires]')) {
    const deadline = Number(el.dataset.expires);
    if (!deadline) continue;
    const seconds = Math.ceil(deadline - Date.now()/1000);
    if (el.hasAttribute('data-discussion-deadline')) {
      el.textContent = seconds > 0 ? `剩余 ${Math.ceil(seconds/60)} 分钟` : '已停止';
    } else if (el.hasAttribute('data-retry-deadline')) {
      el.textContent = seconds > 0 ? `重审剩余 ${seconds} 秒` : '重审已截止';
    } else {
      el.textContent = seconds > 0 ? `剩余 ${seconds} 秒` : '已过期';
    }
    if (seconds <= 0) el.closest('.row').querySelectorAll('[data-approval]').forEach(b => {
      delete b.dataset.busyDisabled;
      b.disabled = true;
    });
  }
}
setInterval(updateDeadlines,1000);

// 话题状态和轮次条只使用固定样式映射，服务端状态不进入 CSS 类名。
function statusHtml(status) {
  const [color,label] = Object.hasOwn(statusLabels,status) ? statusLabels[status] : ['muted','未知状态'];
  return `<span class="${status === 'escalated' ? 'badge' : 'st'} ${color}">${label}</span>`;
}
function turnHtml(t) {
  const max = state.settings?.guard?.max_bot_turns;
  const turns = Number(t.consecutive_bot_turns) || 0;
  // 长轮次按比例显示，右侧保留准确计数。
  const segments = Math.min(8,Math.max(0,max || 0));
  const filled = max ? Math.ceil(turns * segments / max) : 0;
  const bars = Array.from({length: segments},(_,i) => `<i class="${i < filled ? t.status === 'escalated' ? 'w' : 'f' : ''}"></i>`).join('');
  return `<span class="turn-m"><span class="bars">${bars}</span>${t.status === 'escalated' ? '<span class="amber" title="待人工拍板">▲</span>' : ''}<span>${turns}/${max ? h(max) : '—'}</span></span>`;
}
function filteredTopics() {
  const q = state.search.trim().toLowerCase();
  return list(state.topics).filter(t => (state.filter === 'all' || t.status === state.filter) &&
    (state.groupFilter === 'all' || t.chat_id === state.groupFilter) &&
    (!q || [t.topic_title,t.participants_summary,t.t3_thread_id,t.feishu_thread_id].some(v => String(v ?? '').toLowerCase().includes(q))));
}

// 展开区展示真实话题消息和操作，不生成模拟回复。
function messagesHtml(t) {
  const messages = state.messageState ? empty(state.messageState) : state.messages.map(m => {
    const role = Object.hasOwn(roleLabels,m.role) ? m.role : '';
    return `<div class="msg ${role}"><div class="msg-h"><span><span class="badge ${role === 'guard' ? 'amber' : role === 'self-ai' ? 'accent' : ''}">${roleLabels[role] || '未知角色'}</span> ${h(m.sender_name)}</span><span class="num" title="${h(time(m.created_at))}">${h(messageTime(m.created_at))}</span></div><div class="msg-b selectable">${h(m.content)}</div></div>`;
  }).join('') || empty('暂无消息');
  return `<div class="topic-expand">${messages}<div style="display:flex;align-items:center;gap:6px;flex-wrap:wrap;">
    <button class="pop-btn ${t.status === 'escalated' ? 'primary' : ''}" data-copy-topic="${h(t.topic_title)}" title="复制后可在飞书中搜索">${t.status === 'escalated' ? '复制待拍板话题' : '复制话题标题'}</button>
    <button class="pop-btn" data-act-reset="${h(t.feishu_thread_id)}">重置轮次</button>
    <button class="pop-btn" ${t.status==='done'?'hidden':''} data-act-pause="${h(t.feishu_thread_id)}">${t.status === 'paused' ? '恢复' : '暂停'}自动回复</button>
    <button class="pop-btn" data-act-done="${h(t.feishu_thread_id)}" data-done="${t.status !== 'done'}">${t.status === 'done' ? '重新打开' : '标记完成'}</button>
    ${t.t3_thread_id ? `<button class="text-btn" data-act-copy="${h(t.t3_thread_id)}">复制会话 ID</button>` : ''}</div></div>`;
}
function topicRow(t, allowExpand) {
  const expanded = allowExpand && t.feishu_thread_id === state.expandedTopicId;
  return `<div class="topic-group ${expanded ? 'open' : ''}"><div class="row clickable" role="button" tabindex="0" ${allowExpand ? `aria-expanded="${expanded}"` : ''} data-toggle-topic="${h(t.feishu_thread_id)}" data-in-ov="${!allowExpand}">
    <svg class="chev-row" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><path d="M6 4l4 4-4 4"/></svg>
    <div class="who"><div class="name"><span class="t">${h(t.topic_title)}</span>${statusHtml(t.status)}</div><div class="sub">${h(t.participants_summary)} · <code title="${h(t.t3_thread_id)}">${h(t.t3_thread_id)}</code> · ${h(seconds(t.last_duration_ms))} · <span title="${h(time(t.updated_at))}">${h(relativeTime(t.updated_at))}</span></div></div><div class="end">${turnHtml(t)}</div></div>${expanded ? messagesHtml(t) : ''}</div>`;
}
function renderTopics() {
  if (!state.resources.topics?.loaded) {
    const label = state.resources.topics?.phase === 'error' ? '话题读取失败' : '正在读取话题…';
    ['overviewTopics','activityListWrap','activityTableWrap'].forEach(id => $(id).innerHTML = empty(label));
    return;
  }
  const focused = document.activeElement?.dataset?.toggleTopic, inOverview = document.activeElement?.dataset?.inOv;
  const topics = list(state.topics);
  $('overviewTopics').innerHTML = [...topics].sort((a,b) => b.updated_at-a.updated_at).slice(0,5).map(t => topicRow(t,false)).join('') || empty('暂无协作话题，可展开快速开始检查接入进度');
  $('view-overview').querySelector('[data-jump="activity"]').textContent = `全部 ${topics.length} 条 ›`;
  all('#activitySubNav button').forEach(b => b.querySelector('em').textContent = topics.filter(t => b.dataset.subFilter === 'all' || t.status === b.dataset.subFilter).length);
  const filtered = filteredTopics();
  $('activityListWrap').hidden = state.topicMode !== 'list';
  $('activityTableWrap').hidden = state.topicMode !== 'table';
  $('activityListWrap').innerHTML = filtered.map(t => topicRow(t,true)).join('') || empty('没有匹配的话题');
  const key = state.sortKey === 'duration' ? 'last_duration_ms' : 'consecutive_bot_turns';
  const sort = [...filtered].sort((a,b) => (a[key]-b[key])*state.sortDir);
  const sortButton = (key,label) => `<button class="qt-sort ${state.sortKey === key ? 'on' : ''}" data-sort="${key}">${label} ${state.sortKey === key ? state.sortDir > 0 ? '↑' : '↓' : ''}</button>`;
  $('activityTableWrap').innerHTML = sort.length ? `<table class="qt"><thead><tr><th>话题</th><th>状态</th><th>${sortButton('turns','轮次')}</th><th>${sortButton('duration','耗时')}</th><th>T3 Thread</th><th>操作</th></tr></thead><tbody>${sort.map(t => `<tr><td>${h(t.topic_title)}<div class="sub">${h(t.participants_summary)}</div></td><td>${statusHtml(t.status)}</td><td>${turnHtml(t)}</td><td class="num">${h(seconds(t.last_duration_ms))}</td><td><code title="${h(t.t3_thread_id)}">${h(t.t3_thread_id)}</code></td><td><button class="text-btn" data-tbl-open="${h(t.feishu_thread_id)}">查看 ›</button></td></tr>`).join('')}</tbody></table>` : empty('没有匹配的话题');
  if (focused) all('[data-toggle-topic]').find(r => r.dataset.toggleTopic === focused && r.dataset.inOv === inOverview)?.focus({preventScroll:true});
  syncBusyControls();
}

// 在启用的群中显示本机对各个机器人的信任状态。
function trustedPeers(f,g) {
  if (!g.enabled) return '';
  const peers=list(f.colleagues).filter(m=>m.bot_open_id && m.bot_name && m.bot_open_id!==f.bot_open_id);
  if (!peers.length) return '';
  const trusted=m=>list(f.trusted).some(t=>t.app===f.app_id && t.chat===g.id && t.peer===m.bot_open_id);
  return `<details><summary>机器人自动讨论 · 已允许 ${peers.filter(trusted).length} 个机器人</summary>
    <div class="sub">自动处理会回复已登记的真人。允许下方机器人后，双方可在本群原话题内自动追问和反馈。需使用受监督的 T3 会话，停用或修改处理配置后需重新授权。</div>
    ${peers.map(m=>`<div><button class="text-btn" data-trust="${h(m.bot_open_id)}" data-chat="${h(g.id)}" data-enabled="${trusted(m)}">${trusted(m)?'撤销自动讨论':'允许自动讨论'} · ${h(m.bot_name)}</button></div>`).join('')}</details>`;
}

// 渲染本机配置、协作群与团队成员。
function renderFeishu() {
  const f = state.feishu;
  if (!f) return;
  text('dispBotName',f.bot_name || '未配置'); text('dispAppId',f.app_id || '—'); text('dispBotId',f.bot_open_id || '—');
  setStatus($('credentialStatus'),f.has_secret ? '已配置密钥' : '未配置密钥',f.has_secret ? 'green' : 'muted');
  const query = $('groupSearch').value.trim().toLowerCase();
  const groupHint = !f.bot_open_id ? '尚未获取协作群，请先测试连接' : '当前机器人尚未加入协作群';
  const groups = list(f.allowed_groups).filter(g => `${g.name} ${g.id}`.toLowerCase().includes(query));
  $('groupList').innerHTML = groups.map(g => `<div class="row"><div class="who"><div class="name"><span class="t">${h(g.name)}</span></div><div class="sub"><code title="${h(g.id)}">${h(g.id)}</code> · 群类型、成员数不可用</div>${trustedPeers(f,g)}</div><button class="switch" data-gsw="${h(g.id)}" role="switch" aria-checked="${Boolean(g.enabled)}" aria-label="${h(g.name)}"></button></div>`).join('') || empty(query ? '没有匹配的协作群' : groupHint);
  const team = list(f.colleagues);
  text('teamCount',`团队通讯录 · ${team.length} 位成员（设备、本机标识不可用）`);
  $('teamTableWrap').hidden = state.teamMode !== 'table'; $('teamListWrap').hidden = state.teamMode !== 'list';
  // 重名或别名冲突应人工辨别，不把已填 ID 当成唯一匹配。
  const conflicts=ambiguousMembers(team);
  const binding=m=>conflicts.has(m.id)?'名称冲突，按 ID 核对':m.bot_open_id&&m.user_open_id?'已绑定':'待补全';
  const buttons = m => `<button class="text-btn" data-edit-member="${h(m.id)}">编辑</button><button class="text-btn" data-delete-member="${h(m.id)}">删除</button>`;
  $('teamTableWrap').innerHTML = team.length ? `<table class="qt"><thead><tr><th>同事 / 职责</th><th>对应机器人</th><th>绑定状态</th><th>操作</th></tr></thead><tbody>${team.map(m => `<tr><td><b>${h(m.name)}</b><div class="sub">${h(list(m.aliases).join(' / '))}</div></td><td>${h(m.bot_name)}</td><td><details><summary>${binding(m)}</summary>机器人 <code title="${h(m.bot_open_id)}">${h(m.bot_open_id || '不可用')}</code><br>成员 <code title="${h(m.user_open_id)}">${h(m.user_open_id || '不可用')}</code></details></td><td>${buttons(m)}</td></tr>`).join('')}</tbody></table>` : empty('暂无团队成员');
  $('teamListWrap').innerHTML = team.map(m => `<div class="row"><div class="who"><div class="name"><span class="t">${h(m.name)}</span><span class="badge">${h(m.bot_name)}</span></div><div class="sub">${h(list(m.aliases).join(' / '))} · ${binding(m)}</div></div><div class="end">${buttons(m)}</div></div>`).join('') || empty('暂无团队成员');
  renderSwitchLabels(); syncBusyControls(); renderStatus();
}

// 一个成员的同名别名只统计一次，避免把自己判为冲突。
function ambiguousMembers(team) {
  const owners=new Map(),conflicts=new Set();
  for(const m of team)for(const name of [m.name,m.bot_name,...list(m.aliases)]){
    if(!name)continue;
    if(owners.has(name)&&owners.get(name)!==m.id){conflicts.add(m.id);conflicts.add(owners.get(name))}
    owners.set(name,m.id);
  }
  return conflicts;
}

// 对照服务端审计结果区分取消、拒绝与调用失败。
function callStatus(log) {
  if(log.status_code===403 && log.summary==='Local approval cancelled or expired')return '取消或过期';
  return ({200:'成功',400:'参数无效',403:'未获批准',499:'已取消',500:'服务异常',503:'服务不可用'})[log.status_code]||'状态未知';
}

// MCP 地址、工具和审计记录全部来自状态接口。
function renderMcp() {
  const m = state.mcp;
  if (!m) return;
  text('mcpToolCount',`${list(m.tools).length} 个协作工具 · ${m.sessions == null ? '客户端状态未知' : m.sessions ? m.sessions + ' 个会话' : '尚无客户端接入'}`);
  text('copyMcpUrlBtn',m.url ? `${m.url} ⧉` : '—'); inputValue('mcpPort',m.port);
  select('#mcpBindSeg button',m.bind === '0.0.0.0' ? 'lan' : 'local','bind');
  $('mcpTools').innerHTML = list(m.tools).map(t => `<div class="row"><div class="who"><div class="name"><code>${h(t.name)}</code></div><div class="sub">${h(t.description)}</div></div></div>`).join('') || empty('暂无注册工具');
  $('mcpLogs').innerHTML = list(m.logs).map(l => `<div class="row" style="min-height:34px"><code style="color:var(--muted)">${h(time(l.created_at))}</code><span>${h(l.client_name)}</span><code style="flex:1">${h(l.tool_name)} · ${h(l.summary)}</code><code class="${l.status_code >= 400 ? 'amber' : 'green'}">${h(l.status_code)} ${callStatus(l)} · ${h(seconds(l.duration_ms))}</code></div>`).join('') || empty('暂无调用记录');
  renderStatus();
}

// 设置控件始终从完整配置渲染；不覆盖用户正在输入的值。
const systemDark = matchMedia('(prefers-color-scheme: dark)');
// 系统外观变化不应覆盖手动选择。
function applyTheme(theme) {
  document.documentElement.dataset.theme = theme === 'dark' || (theme === 'system' && systemDark.matches) ? 'dark' : 'light';
}
systemDark.addEventListener('change',() => {
  if (state.settings?.ui?.theme === 'system') applyTheme('system');
});
// 同步已保存的外观和护栏。
function renderSettings() {
  const s = state.settings;
  if (!s) return;
  const ui = s.ui || {}, guard = s.guard || {}, update = s.update || {};
  const theme = ui.theme || 'light';
  applyTheme(theme);
  document.body.classList.toggle('side-nav',ui.navigation !== 'top');
  $('sidebar').inert = ui.navigation === 'top';
  document.documentElement.dataset.reduceMotion = ui.reduce_motion ? '1' : '0';
  select('#themeSeg button',theme,'th'); select('#navSeg button',ui.navigation || 'side','nav');
  const custom=![2,4,6].includes(guard.max_bot_turns);
  select('#maxTurnsSeg button',custom?'custom':guard.max_bot_turns,'turns');
  if (document.activeElement!==$('customTurns')) {
    $('customTurnRow').hidden=!custom;
    inputValue('customTurns',guard.max_bot_turns);
  }
  select('#timeoutSeg button',guard.timeout_seconds / 60,'m');
  inputValue('runnerPort',s.runner?.t3_port || '');
  toggle('swAuto',ui.auto_start); toggle('swMotion',ui.reduce_motion); toggle('swNotify',ui.notifications); toggle('swQuit',ui.check_before_quit);
  toggle('swCheck',update.auto_check); toggle('swDownload',update.auto_download);
  inputValue('mirrorPrefix',update.mirror_prefix); inputValue('feedURL',update.custom_feed_url);
  renderSwitchLabels(); syncBusyControls(); renderTopics(); requestAnimationFrame(updateSegThumb);
}

// 更新状态机来自服务端；隐藏提醒不隐藏设置页中的版本详情。
let updateWaitTimer;
// 等待安装时定期复核忙碌状态，避免最后一条通知早于任务结束。
function renderUpdate() {
 clearTimeout(updateWaitTimer);
  const u = state.update;
  if (!u) return;
  const labels = {source:'开发构建，不检查更新',idle:'等待检查',checking:'正在检查',latest:'已是最新版本',found:'发现新版本',downloading:'下载中',ready:'等待安装',waiting:'等待任务完成',available:'可手动更新',applying:'正在安装',installed:'已安装',error:'更新失败'};
  const status = u.status;
 if(status==='waiting')updateWaitTimer=setTimeout(refresh.update,2000);
  text('trayVersion',`版本 ${u.current_version || '—'}`);
  text('updateVersion',`版本 ${u.current_version || '—'}${u.new_version ? ` → ${u.new_version}` : ''}`);
  const label = Object.hasOwn(labels,status) ? labels[status] : '未知状态';
  const checkWarning = u.check_error ? `检查更新失败 · ${u.check_error}` : '';
  const result = status === 'idle' && checkWarning ? '' : label;
  text('updateState',`${result}${status === 'downloading' ? ` · ${u.progress ?? 0}%` : ''}${status === 'error' && u.error ? ` · ${u.error}` : ''}${checkWarning ? (result ? ' · ' : '') + checkWarning : ''}`);
  $('updateDownload').hidden = status !== 'found'; $('updateApply').hidden = status !== 'ready';
  $('updateRelease').hidden = status !== 'available' || !u.url;
  $('updateCheck').disabled = changing || ['source','checking','downloading','applying'].includes(status);
  text('updateCheck',status === 'error' || u.check_error ? '重试检查' : '检查更新');
  const visible = ['found','downloading','ready','waiting','available','error'].includes(status) && !u.dismissed && !u.hidden;
  $('updatePill').hidden = !visible; $('updateDismiss').hidden = !visible;
  const pills = {ready:'重启以更新',waiting:'等待任务完成后更新',available:'可手动更新',error:'更新失败'};
  text('updatePill',status === 'downloading' ? `↓ ${u.progress ?? 0}%` : pills[status] || '↑ 更新');
  syncBusyControls();
}

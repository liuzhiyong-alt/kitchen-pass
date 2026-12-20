/* API 数据模型及请求边界。服务端为持久状态的唯一来源。 */
const state = {
  view: 'overview', overview: null, topics: [], messages: [], feishu: null,
  settings: null, mcp: null, update: null, filter: 'all', groupFilter: 'all',
  search: '', topicMode: 'list', teamMode: 'table', sortKey: 'turns', sortDir: -1,
  expandedTopicId: null, messageState: '', memberId: null, settingsTab: 'runner',
  resources: {}, eventStatus: 'connecting', saveStatus: ''
};
const $ = id => document.getElementById(id);
const all = selector => [...document.querySelectorAll(selector)];

// 模板只插入已转义的文本及属性值；不信任远端字符串。
function escapeHTML(value) {
  return String(value ?? '').replace(/[&<>"']/g, ch => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch]));
}
const h = escapeHTML;
const text = (id, value) => { $(id).textContent = value ?? '—'; };
const empty = message => `<div class="empty">${h(message)}</div>`;
const seconds = ms => Number.isFinite(ms) ? `${(ms / 1000).toFixed(1)} 秒` : '—';
const time = ts => ts ? new Date(ts * (ts < 1e12 ? 1000 : 1)).toLocaleString('zh-CN', {hour12:false}) : '—';
const pathID = id => encodeURIComponent(id);
const list = value => Array.isArray(value) ? value : [];

// 错误信息统一由请求边界处理，凭证请求不展示可能包含密钥的服务端回显。
async function request(path, method = 'GET', body, sensitive = false) {
  const response = await fetch(`/api/${path}`, {
    method, headers: body === undefined ? {} : {'Content-Type':'application/json'},
    ...(body === undefined ? {} : {body: JSON.stringify(body)})
  });
  const raw = await response.text();
  let data = null;
  try { data = raw ? JSON.parse(raw) : null; } catch { /* 非 JSON 时使用 HTTP 状态。 */ }
  // 更新状态中的 error 是业务状态，而非 HTTP 请求失败。
  if (!response.ok || data === null || (data?.error && !(path === 'update/status' && response.ok && data.status === 'error'))) {
    // 只展示本地白名单文案，敏感操作不透传服务器原文。
    const reasons = new Map([['auth','请核对 App ID 和 App Secret。'],['permission','请检查应用权限并发布新版本。'],
      ['member_permission','机器人无法读取群成员。请在飞书开放平台为应用身份开通「获取群成员列表」(im:chat.members:read)，发布生效后再同步。无需重新登录个人账号。'],
      ['network','连接失败，请检查网络后重试。'],['groups','机器人身份已获取，但群列表读取失败，请核对群权限。'],['members','读取群成员失败，请检查机器人是否在群内以及成员读取权限。'],['service','飞书服务不可用，请检查运行模式。']]);
    const error = new Error(reasons.get(data?.reason) || (!sensitive && data?.error ? String(data.error) : `请求失败（HTTP ${response.status}）`));
    error.status = response.status;
    error.details = sensitive ? null : data;
    throw error;
  }
  return data;
}

// 同一资源只应用最新读取结果，避免慢请求覆盖 SSE 更新后的状态。
const versions = {}, pendingReads = {};
function load(key, path, render) {
  const version = versions[key] = (versions[key] || 0) + 1;
  return pendingReads[key] = readResource(key,path,render,version);
}
// 被 SSE 取代的读取等待最新结果，避免错误报告写后刷新失败。
async function readResource(key,path,render,version) {
  const previous = state.resources[key];
  state.resources[key] = {...previous,phase:'loading',loaded:previous?.loaded || false};
  renderResourceStatus();
  try {
    const value = await request(path,'GET',undefined,key === 'feishu');
    if (versions[key] !== version) return pendingReads[key];
    state[key] = value;
    state.resources[key] = {phase:'ready',loaded:true};
    render();
    return true;
  } catch (error) {
    if (versions[key] !== version) return pendingReads[key];
    state.resources[key] = {phase:'error',loaded:previous?.loaded || false,error:error.message};
    return false;
  } finally { renderResourceStatus(); syncBusyControls(); }
}
const refresh = {
  overview: () => load('overview','overview',renderStatus),
  topics: () => load('topics','topics',renderTopics),
  feishu: () => load('feishu','feishu',renderFeishu),
  settings: () => load('settings','settings',renderSettings),
  mcp: () => load('mcp','mcp/status',renderMcp),
  update: () => load('update','update/status',renderUpdate)
};

// 写入失败与写入成功但刷新失败是两个不同结果。
let changing = false;
const writeSelectors = '#modeField,#feishuSwitch,#traySwitch,#topListenBtn,#refreshBtn,#fmSaveBtn,#fmTestBtn,#testFeishuBtn,#mmSaveBtn,#syncTeamBtn,#importTeamBtn,#mcpPort,#runnerPort,#fmSaveTest,#fmAppId,#fmBotName,#fmSecret,[data-act-done],#customTurns,#saveTurns,#mirrorPrefix,#feedURL,#updateCheck,#updateDownload,#updateApply,#updateDismiss,#themeBtn,#sideToggleA,#sideToggleB,#view-settings .segs button,#view-settings .switch,#mcpBindSeg button,[data-approval],[data-gsw],[data-delete-member],[data-act-reset],[data-act-pause],#confirmAction';
function syncBusyControls() {
  all(writeSelectors).forEach(b => {
    if (changing && !b.disabled) { b.disabled = true; b.dataset.busyDisabled = 'true'; }
    else if (!changing && b.dataset.busyDisabled) { b.disabled = false; delete b.dataset.busyDisabled; }
  });
}
function setChanging(on) {
  changing = on; syncBusyControls(); renderResourceStatus();
}
async function mutate(path, method, body, keys, success, sensitive = false) {
  if (changing) { showToast('正在保存，请稍后'); return false; }
  state.saveStatus = ''; setChanging(true);
  try {
    await request(path, method, body, sensitive);
    const results = await Promise.all(keys.map(k => refresh[k]()));
    if (results.includes(false)) {
      state.saveStatus = '操作已提交，但刷新失败；显示的数据可能已过期。';
      showToast(state.saveStatus);
    } else if (success) showToast(success);
    return true;
  } catch (error) {
    state.saveStatus = `操作失败：${error.message}`;
    showToast(state.saveStatus);
    return false;
  } finally { setChanging(false); renderUpdate(); }
}

// 展开时请求真实消息，切换话题后丢弃旧响应。
async function loadMessages() {
  const id = state.expandedTopicId;
  if (!id) return;
  const version = versions.messages = (versions.messages || 0) + 1;
  state.messageState = '读取中…';
  renderTopics();
  try {
    const messages = await request(`topics/${pathID(id)}/messages`);
    if (state.expandedTopicId !== id || versions.messages !== version) return;
    state.messages = list(messages);
    state.messageState = '';
  } catch (error) {
    if (state.expandedTopicId !== id || versions.messages !== version) return;
    state.messageState = `读取失败：${error.message}`;
  }
  renderTopics();
}

// EventSource 自带断线重连；事件仅触发资源失效，不直接信任事件载荷。
function connectEvents() {
  const events = new EventSource('/api/events');
  events.addEventListener('open', () => { state.eventStatus = 'connected'; renderResourceStatus(); Object.values(refresh).forEach(fn => fn()); });
  events.addEventListener('error', () => { state.eventStatus = 'reconnecting'; renderResourceStatus(); });
  events.addEventListener('status.changed', () => { refresh.overview(); refresh.feishu(); refresh.settings(); });
  // 在途请求变化可能改变更新包的可安装状态。
  for(const name of ['topic.updated','approval.changed','mcp.called'])events.addEventListener(name,()=>{
    if(['ready','waiting'].includes(state.update?.status))refresh.update();
  });
  events.addEventListener('topic.updated', () => { refresh.topics(); refresh.overview(); loadMessages(); });
  events.addEventListener('mcp.called', () => { refresh.mcp(); refresh.overview(); });
  events.addEventListener('approval.changed', () => { refresh.overview(); refresh.topics(); });
  events.addEventListener('update.changed', refresh.update);
  events.addEventListener('app.draining', () => showToast('正在等待活跃话题处理完成后退出'));
  events.addEventListener('app.quit.confirm', () => quit());
  window.addEventListener('pagehide', () => events.close(), {once:true});
}

// 桌面由后端打开，普通浏览器先断开 opener 再导航，拦截弹窗时允许重试。
async function openExternal(target) {
  const result = target === 't3' ? await request('t3/login','POST',{})
    : await request('app/open','POST',{target});
  if (result.opened) return;
  if (!result.url) throw new Error('页面地址不可用，请重试');
  const tab = window.open('about:blank','_blank');
  if (!tab) throw new Error('请允许此站点打开弹窗后重试');
  tab.opener = null;
  tab.location.replace(result.url);
}

/* API 数据模型及请求边界。服务端为持久状态的唯一来源。 */
const state = {
  view: 'overview', overview: null, topics: [], messages: [], feishu: null,
  settings: null, mcp: null, update: null, filter: 'all', groupFilter: 'all',
  search: '', topicMode: 'list', teamMode: 'table', sortKey: 'turns', sortDir: -1,
  expandedTopicId: null, messageState: '', memberId: null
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
  if (!response.ok || data?.error) {
    const error = new Error(!sensitive && data?.error ? String(data.error) : `请求失败（HTTP ${response.status}）`);
    error.status = response.status;
    error.details = sensitive ? null : data;
    throw error;
  }
  return data;
}

// 同一资源只应用最新读取结果，避免慢请求覆盖 SSE 更新后的状态。
const versions = {};
async function load(key, path, render) {
  const version = versions[key] = (versions[key] || 0) + 1;
  try {
    const value = await request(path,'GET',undefined,key === 'feishu');
    if (versions[key] !== version) return;
    state[key] = value;
    render();
  } catch (error) {
    if (versions[key] === version) showToast(`读取失败：${error.message}`);
  }
}
const refresh = {
  overview: () => load('overview','overview',renderStatus),
  topics: () => load('topics','topics',renderTopics),
  feishu: () => load('feishu','feishu',renderFeishu),
  settings: () => load('settings','settings',renderSettings),
  mcp: () => load('mcp','mcp/status',renderMcp),
  update: () => load('update','update/status',renderUpdate)
};

// 更新成功后再读取持久状态；失败时保留已加载的值，不做乐观成功反馈。
let changing = false;
async function mutate(path, method, body, keys, success, sensitive = false) {
  if (changing) { showToast('正在保存，请稍后'); return false; }
  changing = true;
  try {
    await request(path, method, body, sensitive);
    await Promise.all(keys.map(k => refresh[k]()));
    if (success) showToast(success);
    return true;
  } catch (error) {
    showToast(`操作失败：${error.message}`);
    return false;
  } finally { changing = false; }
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
  events.addEventListener('open', () => Object.values(refresh).forEach(fn => fn()));
  events.addEventListener('status.changed', () => { refresh.overview(); refresh.feishu(); });
  events.addEventListener('topic.updated', () => { refresh.topics(); refresh.overview(); loadMessages(); });
  events.addEventListener('mcp.called', () => { refresh.mcp(); refresh.overview(); });
  events.addEventListener('approval.changed', () => { refresh.overview(); showToast('发送确认状态已更新，请查看总览'); });
  events.addEventListener('update.changed', refresh.update);
  events.addEventListener('app.draining', () => showToast('正在等待活跃话题处理完成后退出'));
  events.addEventListener('app.quit.confirm', () => quit());
  window.addEventListener('pagehide', () => events.close(), {once:true});
}

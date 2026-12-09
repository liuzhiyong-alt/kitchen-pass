document.documentElement.dataset.platform = /Mac/.test(navigator.platform) ? 'mac' : 'other';
const VIEW_META = {
  overview: ['使用', '总览'],
  activity: ['使用', '话题'],
  feishu: ['连接', '飞书与团队'],
  mcp: ['连接', 'MCP 服务'],
  settings: ['设置', '全部设置']
};

let toastTimer = null;
// 提示真实请求结果及错误。
function showToast(msg) {
  const el = document.getElementById('toast');
  el.textContent = msg;
  el.classList.add('show');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => el.classList.remove('show'), 2100);
}

// 保存成功后短暂高亮对应行。
function flashRow(id) {
  const el = document.getElementById(id);
  if (!el) return;
  el.classList.remove('flash');
  void el.offsetWidth;
  el.classList.add('flash');
}

// 品牌铃铛微动效。
function ringBells() {
  ['sideBell', 'topBell'].forEach(id => {
    const el = document.getElementById(id);
    if (!el) return;
    el.classList.remove('ring'); void el.offsetWidth; el.classList.add('ring');
  });
}

// 对齐顶部导航选中背景。
function updateSegThumb() {
  const btns = Array.from(document.querySelectorAll('#segNav button'));
  const active = btns.find(b => b.dataset.view === state.view);
  const thumb = document.getElementById('segThumb');
  if (active && thumb) {
    thumb.style.width = `${active.offsetWidth}px`;
    thumb.style.transform = `translateX(${active.offsetLeft - 2}px)`;
  }
}

/* ==========================================================================
   毛玻璃弹出菜单 .pop（从触发按钮中点生长，关闭带 .leaving 缩回动画）
   ========================================================================== */
let activePopAnchor = null;
// 关闭当前菜单。
function closePopover() {
  const pop = document.getElementById('popover');
  if (pop.hidden) return;
  if (activePopAnchor) { activePopAnchor.classList.remove('open'); activePopAnchor = null; }
  pop.classList.add('leaving');
  setTimeout(() => { if (pop.classList.contains('leaving')) { pop.hidden = true; pop.classList.remove('leaving'); } }, 150);
}

// 从触发控件展开菜单。
function openPopover(anchorEl, options, currentVal, onSelect, searchable = false) {
  const pop = document.getElementById('popover');
  if (!pop.hidden && activePopAnchor === anchorEl) { closePopover(); return; }
  if (activePopAnchor) activePopAnchor.classList.remove('open');
  activePopAnchor = anchorEl;
  anchorEl.classList.add('open');

  const rect = anchorEl.getBoundingClientRect();
  const popW = 248;
  let left = Math.min(window.innerWidth - popW - 10, Math.max(10, rect.left + rect.width / 2 - popW / 2));
  pop.style.left = `${left}px`;
  pop.style.top = `${rect.bottom + 5}px`;
  pop.style.setProperty('--ox', `${Math.round(rect.left + rect.width / 2 - left)}px`);

  const searchWrap = document.getElementById('popSearchWrap');
  const searchInp = document.getElementById('popSearchInput');
  searchWrap.hidden = !searchable;
  searchInp.value = '';

  function renderList(q = '') {
    const low = q.trim().toLowerCase();
    const list = options.filter(o => !low || o.label.toLowerCase().includes(low) || (o.sub || '').toLowerCase().includes(low));
    document.getElementById('popList').innerHTML = list.map(o => `
      <li class="${o.value === currentVal ? 'cur' : ''}" data-val="${escapeHTML(o.value)}" ${o.disabled ? 'aria-disabled="true" style="opacity:.45;pointer-events:none;"' : ''}>
        <span class="ck">${o.value === currentVal ? '✓' : ''}</span>
        <span>${escapeHTML(o.label)}</span>
        ${o.sub ? `<span class="sub-r">${escapeHTML(o.sub)}</span>` : ''}
      </li>
    `).join('');
  }
  renderList();
  searchInp.oninput = () => renderList(searchInp.value);

  document.getElementById('popList').onclick = (e) => {
    const li = e.target.closest('li[data-val]');
    if (!li || li.getAttribute('aria-disabled') === 'true') return;
    onSelect(li.dataset.val);
    closePopover();
  };

  pop.classList.remove('leaving');
  pop.hidden = false;
  if (searchable) setTimeout(() => searchInp.focus(), 40);
}

// 打开模态弹窗并播放进入动效。
function openModal(id) {
  const m = document.getElementById(id);
  m.classList.remove('leaving');
  m.hidden = false;
}
// 关闭弹窗并清空凭证输入。
function closeModal(id) {
  const m = document.getElementById(id);
  if (id === 'feishuModal') $('fmSecret').value = '';
  if (m.hidden) return;
  m.classList.add('leaving');
  setTimeout(() => { if (m.classList.contains('leaving')) { m.hidden = true; m.classList.remove('leaving'); } }, 150);
}

/* ==========================================================================
   视图与渲染
   ========================================================================== */
// 切换五页导航及子菜单。
function setView(v) {
  state.view = v;
  Object.keys(VIEW_META).forEach(k => document.getElementById(`view-${k}`).hidden = (k !== v));
  document.querySelectorAll('.side-item[data-view], #segNav button[data-view]').forEach(b => b.classList.toggle('on', b.dataset.view === v));
  document.getElementById('crumbGroup').textContent = VIEW_META[v][0];
  document.getElementById('crumbTitle').textContent = VIEW_META[v][1];

  // 根据当前页面同步子菜单展开状态。
  const actOpen = v === 'activity';
  document.getElementById('activitySubWrap').classList.toggle('open', actOpen);
  document.getElementById('sideActivityBtn').setAttribute('aria-expanded', String(actOpen));
  const setOpen = (v === 'settings');
  document.getElementById('settingsSubWrap').classList.toggle('open', setOpen);
  document.getElementById('sideSettingsBtn').setAttribute('aria-expanded', String(setOpen));
  if (setOpen) document.querySelectorAll('.set-panel').forEach(p => p.hidden = false);
  requestAnimationFrame(updateSegThumb);
}

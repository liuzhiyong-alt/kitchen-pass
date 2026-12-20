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
function closePopover(restore = true) {
  const pop = $('popover');
  if (pop.hidden || !activePopAnchor) return;
  const anchor = activePopAnchor;
  anchor.classList.remove('open'); anchor.setAttribute('aria-expanded','false'); activePopAnchor = null;
  pop.classList.add('leaving');
  if (restore) anchor.focus();
  setTimeout(() => { if (pop.classList.contains('leaving')) { pop.hidden = true; pop.classList.remove('leaving'); } }, 150);
}

// 从触发控件展开菜单。
function openPopover(anchorEl, options, currentVal, onSelect, searchable = false) {
  const pop = document.getElementById('popover');
  if (!pop.hidden && activePopAnchor === anchorEl) { closePopover(); return; }
  if (activePopAnchor) closePopover(false);
  activePopAnchor = anchorEl;
  anchorEl.classList.add('open'); anchorEl.setAttribute('aria-expanded','true');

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
      <li role="menuitemradio" aria-checked="${o.value === currentVal}" tabindex="${o.disabled ? -1 : 0}" class="${o.value === currentVal ? 'cur' : ''}" data-val="${escapeHTML(o.value)}" ${o.disabled ? 'aria-disabled="true" style="opacity:.45;pointer-events:none;"' : ''}>
        <span class="ck">${o.value === currentVal ? '✓' : ''}</span>
        <span>${escapeHTML(o.label)}</span>
        ${o.sub ? `<span class="sub-r">${escapeHTML(o.sub)}</span>` : ''}
      </li>
    `).join('') || '<li role="status">无匹配选项</li>';
  }
  renderList();
  searchInp.oninput = () => renderList(searchInp.value);

  document.getElementById('popList').onclick = (e) => {
    const li = e.target.closest('li[data-val]');
    if (!li || li.getAttribute('aria-disabled') === 'true') return;
    closePopover();
    onSelect(li.dataset.val);
  };

  // 搜索框、菜单项均可通过方向键及 Enter 访问。
  pop.onkeydown = e => {
    const items = all('#popList [tabindex="0"]');
    const index = items.indexOf(document.activeElement);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const next = index < 0 ? (e.key === 'ArrowDown' ? 0 : items.length-1) : (index + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length;
      items[next]?.focus();
    } else if (index >= 0 && ['Enter',' '].includes(e.key)) { e.preventDefault(); items[index].click(); }
    else if (e.key === 'Tab') closePopover();
  };
  pop.classList.remove('leaving');
  pop.hidden = false;
  (searchable ? searchInp : pop.querySelector('[aria-checked="true"][tabindex="0"]') || pop.querySelector('[tabindex="0"]'))?.focus();
}

// 模态弹窗与快捷面板共用焦点管理，关闭后恢复触发控件。
const dialogFocus = new Map();
function focusable(container) {
  return [...container.querySelectorAll('button:not(:disabled), input:not(:disabled), textarea:not(:disabled), select:not(:disabled), a[href], [tabindex="0"]')].filter(el => el.getClientRects().length);
}
function openModal(id,anchor = document.activeElement) {
  const m = $(id);
  if (!m.hidden && !m.classList.contains('leaving')) return;
  closePopover(false);
  if (id !== 'trayPop' && !$('trayPop').hidden) closeModal('trayPop');
  dialogFocus.set(id,anchor);
  m.classList.remove('leaving'); m.hidden = false;
  if (id !== 'trayPop') document.querySelector('.app-shell').inert = true;
  const dialog = m.querySelector('[role="dialog"]') || m;
  dialog.tabIndex = -1;
  (m.querySelector('input:not([type="hidden"]), textarea') || focusable(m)[0] || dialog).focus();
}
// 关闭弹窗并清空凭证输入。
function closeModal(id) {
  const m = $(id);
  if (m.hidden || m.classList.contains('leaving')) return;
  if (changing && ['feishuModal','memberModal','confirmModal'].includes(id)) { showToast('操作进行中，请稍候'); return; }
  if (id === 'feishuModal') {
    $('fmSecret').value = '';
    $('fmSecret').type = 'password';
    text('fmReveal','显示密钥');
    credentialHint('');
  }
  if (id === 'confirmModal') invalidateConfirmation();
  m.hidden = true;
  const previous = dialogFocus.get(id);
  dialogFocus.delete(id);
  if (id !== 'trayPop' && ![...dialogFocus.keys()].some(key => key !== 'trayPop')) document.querySelector('.app-shell').inert = false;
  const replacement = previous?.dataset && all('button').find(b => ['editMember','deleteMember'].some(key => previous.dataset[key] && previous.dataset[key] === b.dataset[key]));
  const target = previous?.isConnected && previous !== document.body && previous.getClientRects().length ? previous : replacement;
  if (target?.getClientRects().length) target.focus();
  else (focusable($(`view-${state.view}`))[0] || $('trayBtn')).focus();
}
// Tab 在当前弹窗内循环，即使写入时部分控件被禁用也不逸出。
function handleDialogKey(e) {
  const id = [...dialogFocus.keys()].at(-1);
  if (!id) return;
  if (e.key === 'Escape') { e.preventDefault(); closeModal(id); return; }
  if (e.key !== 'Tab') return;
  const m = $(id), items = focusable(m), i = items.indexOf(document.activeElement);
  if (!items.length) { e.preventDefault(); (m.querySelector('[role="dialog"]') || m).focus(); }
  else if (i < 0 || (e.shiftKey ? i === 0 : i === items.length - 1)) { e.preventDefault(); items[e.shiftKey ? items.length-1 : 0].focus(); }
}

/* ==========================================================================
   视图与渲染
   ========================================================================== */
// 切换五页导航及子菜单。
function setView(v) {
  state.view = v;
  try { localStorage.setItem('kp.view',v); } catch { /* 禁用存储时仅保留当前窗口状态。 */ }
  all('.nav-sub .cur').forEach(b => b.classList.remove('cur'));
  Object.keys(VIEW_META).forEach(k => document.getElementById(`view-${k}`).hidden = (k !== v));
  document.querySelectorAll('.side-item[data-view], #segNav button[data-view]').forEach(b => {
    const active = b.dataset.view === v;
    b.classList.toggle('on',active); b.setAttribute('aria-current',active ? 'page' : 'false');
  });
  document.getElementById('crumbGroup').textContent = VIEW_META[v][0];
  document.getElementById('crumbTitle').textContent = VIEW_META[v][1];

  // 子菜单保留展开选择；进入设置或话题时同步当前筛选和面包屑。
  if (v === 'activity') { setSubOpen('activity',true); syncTopicNavigation(); }
  if (v === 'settings') { setSubOpen('settings',true); selectSettingsTab(state.settingsTab); }
  requestAnimationFrame(updateSegThumb);
}
// 折叠菜单保留过渡动画，但立即从键盘和无障碍树中排除。
function setSubOpen(key, open) {
  const wrap = $(`${key}SubWrap`);
  wrap.classList.toggle('open',open); wrap.inert = !open;
  $(`side${key === 'activity' ? 'Activity' : 'Settings'}Btn`).setAttribute('aria-expanded',String(open));
}
// 单一筛选状态驱动侧栏和面包屑。
function syncTopicNavigation() {
  all('#activitySubNav button').forEach(b => {
    const active = b.dataset.subFilter === state.filter;
    b.classList.toggle('cur',active && state.view === 'activity'); b.setAttribute('aria-pressed',String(active));
    if (active && state.view === 'activity') text('crumbTitle',b.querySelector('span').textContent);
  });
}
function selectSettingsTab(tab) {
  state.settingsTab = tab;
  $('settingsSection').value = tab;
  all('#settingsSubNav button').forEach(b => {
    const active = b.dataset.setTab === tab;
    b.classList.toggle('cur',active && state.view === 'settings'); b.setAttribute('aria-pressed',String(active));
    if (active && state.view === 'settings') text('crumbTitle',b.textContent);
  });
  all('.set-panel').forEach(p => p.hidden = p.dataset.panel !== tab);
}

'use strict';
/* 空探 · 域名资产测绘管理 前端逻辑（零依赖，hash 驱动视图切换） */

/* ---------- 状态 ---------- */
const state = {
  view: 'overview',
  domains: { limit: 20, offset: 0, group: '', queried: '', priority: '', q: '', selected: {}, sizeInit: false },
  assets: { limit: 20, offset: 0, sizeInit: false },
  links: { limit: 20, offset: 0, sizeInit: false },
  other: { limit: 20, offset: 0, sizeInit: false },
  results: { limit: 20, offset: 0, sizeInit: false },
  history: { limit: 20, offset: 0, sizeInit: false },
};
const CRED_KEY = 'kongtan.cred.v1';

/* ---------- 时间：人类界面统一北京时间（UTC+8），库内 UTC ---------- */
const TZ_CN = 'Asia/Shanghai';
// UTC ISO 文本 → 北京时间展示（如 2026-12-20 10:00）
function fmtCN(iso) {
  if (!iso) return '-';
  const d = new Date(iso);
  if (isNaN(d)) return iso;
  return d.toLocaleString('zh-CN', {
    timeZone: TZ_CN, year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', hour12: false,
  }).replaceAll('/', '-');
}
// datetime-local 值（北京时间，如 2026-12-20T10:00）→ UTC ISO（库内格式）
function localToUTC(localValue) {
  if (!localValue) return null;
  const d = new Date(localValue + '+08:00'); // 明确按北京时间解析
  if (isNaN(d)) return null;
  return d.toISOString().replace(/\.\d{3}Z$/, 'Z');
}
// UTC ISO → datetime-local 控件值（北京时间）
function utcToLocalInput(iso) {
  if (!iso) return '';
  const d = new Date(iso);
  if (isNaN(d)) return '';
  const p = new Intl.DateTimeFormat('sv-SE', {
    timeZone: TZ_CN, year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', hour12: false,
  }).format(d);
  return p.replace(' ', 'T');
}
// 默认执行时间：北京时间明天整点（如现在 15:30 → 明天 02:00）
function defaultRunLocal() {
  const now = new Date();
  const bj = new Date(now.toLocaleString('en-US', { timeZone: TZ_CN }));
  bj.setDate(bj.getDate() + 1);
  bj.setHours(2, 0, 0, 0);
  const pad = n => String(n).padStart(2, '0');
  return `${bj.getFullYear()}-${pad(bj.getMonth() + 1)}-${pad(bj.getDate())}T${pad(bj.getHours())}:${pad(bj.getMinutes())}`;
}
const $ = id => document.getElementById(id);

/* ---------- 统一请求封装 ---------- */
async function api(path, opts = {}) {
  const h = { ...(opts.headers || {}) };
  const k = localStorage.getItem(CRED_KEY);
  if (k) h['Authorization'] = 'Bearer ' + k;
  if (opts.body) h['Content-Type'] = 'application/json';
  const r = await fetch('/api/' + path, { ...opts, headers: h });
  if (r.status === 401) { openCred(); throw new Error('未授权'); }
  const d = await r.json().catch(() => ({}));
  if (!r.ok || d.ok === false) throw new Error(d.error || ('HTTP ' + r.status));
  return d.data;
}

/* ---------- Toast ---------- */
function toast(msg, type = 'info') {
  const el = document.createElement('div');
  el.className = 'toast ' + type;
  el.textContent = msg;
  $('toasts').appendChild(el);
  setTimeout(() => el.remove(), 4000);
}

/* ---------- 主题（三态循环） ---------- */
const THEMES = ['auto', 'light', 'dark'];
function applyTheme(t) {
  if (t === 'auto') { delete document.documentElement.dataset.theme; }
  else { document.documentElement.dataset.theme = t; }
  localStorage.setItem('kongtan.theme', t);
}
(function initTheme() {
  const t = localStorage.getItem('kongtan.theme') || 'auto';
  applyTheme(t);
})();
$('theme-toggle').onclick = () => {
  const cur = localStorage.getItem('kongtan.theme') || 'auto';
  applyTheme(THEMES[(THEMES.indexOf(cur) + 1) % 3]);
};

/* ---------- 视图切换（hash 驱动） ---------- */
const VIEW_TITLES = {
  overview: ['仪表盘', '总览'], domains: ['域名管理', '资产域'], assets: ['资产视图', '归一化去重'], links: ['资源线索', 'link 解析'], other: ['其他资产', '人工录入'], results: ['查询结果', '明细'],
  history: ['查询历史', '流水'], tasks: ['任务与调度', '执行'], keys: ['API Key', '凭证'],
  blacklist: ['黑名单', '过滤'], policy: ['扫描策略', '配置'],
};
function go(view) {
  state.view = view;
  document.querySelectorAll('[data-view]').forEach(s => { s.hidden = s.dataset.view !== view; });
  document.querySelectorAll('[data-nav]').forEach(a => a.classList.toggle('on', a.dataset.nav === view));
  const t = VIEW_TITLES[view] || [view, ''];
  $('view-title').textContent = t[0]; $('view-sub').textContent = t[1];
  document.title = '空探 · ' + t[0];
  closeNav();
  render(view);
  location.hash = view;
}
window.addEventListener('hashchange', () => {
  const v = location.hash.slice(1) || 'overview';
  if (v !== state.view) go(v);
});

/* 移动端抽屉 */
function openNav() { $('sidebar').classList.add('open'); $('nav-veil').classList.add('open'); $('nav-btn').setAttribute('aria-expanded', 'true'); }
function closeNav() { $('sidebar').classList.remove('open'); $('nav-veil').classList.remove('open'); $('nav-btn').setAttribute('aria-expanded', 'false'); }
$('nav-btn').onclick = () => $('sidebar').classList.contains('open') ? closeNav() : openNav();
$('nav-veil').onclick = closeNav;
document.querySelectorAll('[data-nav]').forEach(a => a.addEventListener('click', e => { e.preventDefault(); go(a.dataset.nav); }));

/* ---------- 模态框 ---------- */
let modalOK = null;
function openModal(title, bodyHTML, onOK, hint = '', okLabel = '确定') {
  $('modal-title').textContent = title;
  $('modal-hint').textContent = hint;
  $('modal-body').innerHTML = bodyHTML;
  $('modal-ok').textContent = okLabel;
  modalOK = onOK;
  $('modal-veil').hidden = false;
}
function closeModal() { $('modal-veil').hidden = true; modalOK = null; }
$('modal-cancel').onclick = closeModal;
$('modal-veil').onclick = e => { if (e.target === $('modal-veil')) closeModal(); };
$('modal-ok').onclick = async () => {
  if (!modalOK) return closeModal();
  try { await modalOK(); closeModal(); } catch (e) { toast(e.message, 'error'); }
};
function mv(id, label, type = 'text', value = '', placeholder = '') {
  return `<label class="mv">${label}<input id="${id}" type="${type}" value="${esc(value)}" placeholder="${esc(placeholder)}"></label>`;
}
function msel(id, label, options, value = '') {
  const opts = options.map(o => `<option value="${esc(o[0])}" ${String(o[0]) === String(value) ? 'selected' : ''}>${esc(o[1])}</option>`).join('');
  return `<label class="mv">${label}<select id="${id}">${opts}</select></label>`;
}
function mchk(id, label, checked) {
  return `<label class="mv chk"><input id="${id}" type="checkbox" ${checked ? 'checked' : ''}> ${esc(label)}</label>`;
}
function esc(s) {
  return String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
}

/* ---------- 凭证 ---------- */
function openCred(err) { $('cred-err').hidden = !err; if (err) $('cred-err').textContent = err; $('cred-veil').hidden = false; $('cred-input').focus(); }
$('cred-ok').onclick = () => {
  const v = $('cred-input').value.trim();
  localStorage.setItem(CRED_KEY, v);
  $('cred-veil').hidden = true;
  render(state.view);
};

/* ---------- 分页 ---------- */
function renderPager(el, total, st, onPage) {
  el.innerHTML = '';
  const pages = Math.max(1, Math.ceil(total / st.limit));
  const cur = Math.floor(st.offset / st.limit) + 1;
  const mk = (label, offset, dis) => {
    const b = document.createElement('button');
    b.textContent = label; b.className = 'xs'; b.disabled = dis;
    b.onclick = () => onPage(offset);
    return b;
  };
  el.append(mk('‹', st.offset - st.limit, cur <= 1),
    Object.assign(document.createElement('span'), { textContent: ` 第 ${cur}/${pages} 页 · 共 ${total} 条 ` }),
    mk('›', st.offset + st.limit, cur >= pages));
}

/* ---------- 渲染分发 ---------- */
async function render(view) {
  try {
    if (view === 'overview') await renderOverview();
    else if (view === 'domains') await renderDomains();
    else if (view === 'assets') await renderAssets();
    else if (view === 'links') await renderLinks();
    else if (view === 'other-assets') await renderOtherAssets();
    else if (view === 'mcp') await renderMCP();
    else if (view === 'results') await renderResults();
    else if (view === 'history') await renderHistory();
    else if (view === 'tasks') await renderTasks();
    else if (view === 'keys') await renderKeys();
    else if (view === 'blacklist') await renderBlacklist();
    else if (view === 'policy') await renderPolicy();
    $('toasts').querySelectorAll('.error:not(.kept)').forEach(e => e.remove());
  } catch (e) {
    if (e.message !== '未授权') toast('加载失败: ' + e.message, 'error');
  }
}

/* ---------- 仪表盘 ---------- */
async function renderOverview() {
  const o = await api('overview');
  const stat = (v, k, tone = '') => `<div class="stat-card ${tone}"><div class="v">${v}</div><div class="k">${k}</div></div>`;
  $('ov-stats').innerHTML =
    stat(o.domain_total, '域名总数') + stat(o.domain_pending, '待查询', o.domain_pending ? 'warn' : '') +
    stat(o.domain_queried, '已查询') + stat(o.group_count, '域名组') +
    stat(o.enabled_keys, '启用 Key', o.enabled_keys ? '' : 'bad') + stat(o.pending_schedules, '待执行调度');
  // 超大域名提醒卡
  const od = o.oversized_domains || [];
  $('ov-oversize').hidden = od.length === 0;
  $('ov-oversize-body').innerHTML = od.map(d =>
    `<div class="alert-item"><b>${esc(d.domain)}</b> 预估消耗 ${d.last_cost}${d.max_credit ? ' / 上限 ' + d.max_credit : ''} · ${esc(d.last_time)}</div>`).join('');
  // 各组进度
  const gb = $('ov-groups').querySelector('tbody');
  gb.innerHTML = (o.groups || []).map(g => {
    const eff = g.domain_count - g.blocked_count;
    const pct = eff ? Math.round(g.queried_count * 100 / eff) : 0;
    return `<tr><td>${esc(g.name)}</td><td class="num">${g.domain_count}</td>
      <td class="num">${g.blocked_count ? `<span class="tag warn">${g.blocked_count} 在黑名单</span>` : '-'}</td>
      <td class="num">${g.queried_count}</td>
      <td><div class="bar"><div class="bar-in" style="width:${pct}%"></div></div><span class="note">${pct}%（不含黑名单 ${eff} 个）</span></td></tr>`;
  }).join('') || '<tr><td colspan="5" class="empty-row">暂无分组</td></tr>';
  // 最近轮次
  const rb = $('ov-recent').querySelector('tbody');
  rb.innerHTML = (o.recent_history || []).map(hx => {
    const [cls, txt] = HIST_STATUS[hx.status] || ['', hx.status];
    return `<tr><td>${esc(hx.domain_name)}</td><td><span class="tag ${cls}">${txt}</span></td>
      <td class="num">${hx.fetched_count}</td><td class="num">${hx.cost ?? '-'}</td><td>${fmtCN(hx.started_at)}</td></tr>`;
  }).join('') || '<tr><td colspan="5" class="empty-row">暂无查询记录</td></tr>';
}

const HIST_STATUS = { 0: ['ok', '成功'], 1: ['warn', '部分完成'], 2: ['bad', '失败'] };
const PRIORITY = { 2: '高', 1: '中', 0: '低' };

/* ---------- 域名管理 ---------- */
async function renderDomains() {
  const st = state.domains;
  const gs = await api('groups');
  const gsel = $('dm-group');
  const cur = gsel.value;
  gsel.innerHTML = '<option value="">全部组</option>' + gs.items.map(g => `<option value="${g.id}">${esc(g.name)}</option>`).join('');
  if (cur) gsel.value = cur;
  const p = new URLSearchParams();
  if (st.group) p.set('group_id', st.group);
  if (st.queried !== '') p.set('queried', st.queried);
  if (st.priority !== '') p.set('priority', st.priority);
  if (st.q) p.set('q', st.q);
  p.set('limit', st.limit); p.set('offset', st.offset);
  const d = await api('domains?' + p);
  const bl = await api('blacklist?limit=1000');
  const blSet = new Set((bl.items || []).map(b => b.value.toLowerCase()));
  $('dm-count').textContent = `共 ${d.total} 条`;
  const tb = $('dm-table').querySelector('tbody');
  const sel = state.domains.selected || {};
  tb.innerHTML = (d.items || []).map(x => `<tr>
    <td><input type="checkbox" class="dm-sel" data-id="${x.id}" data-name="${esc(x.domain)}" ${sel[x.id] ? 'checked' : ''}></td>
    <td>${esc(x.domain)}${blSet.has(x.domain.toLowerCase()) ? ' <span class="tag warn" title="在黑名单中，不参与待查询队列">黑名单</span>' : ''}${x.asset_type && x.asset_type !== 'domain' ? ` <span class="tag warn">${x.asset_type === 'cidr' ? 'IP段' : 'IP'}</span>` : ''}</td>
    <td>${esc(x.group_name)}</td>
    <td>${PRIORITY[x.priority] || x.priority}</td>
    <td><span class="tag ${x.is_queried ? 'ok' : 'neutral'}">${x.is_queried ? '已查询' : '待查询'}</span></td>
    <td>${fmtCN(x.last_query_time)}</td><td>${esc(x.last_query_platform || '-')}</td>
    <td class="col-actions">
      <button class="xs" data-act="prio" data-id="${x.id}" data-v="${x.priority}">优先级</button>
      <button class="xs" data-act="move" data-id="${x.id}">换组</button>
      <button class="xs danger" data-act="del" data-id="${x.id}" data-name="${esc(x.domain)}">删除</button>
    </td></tr>`).join('') || '<tr><td colspan="7" class="empty-row">暂无域名，点击「新增域名」或「批量导入」开始</td></tr>';
  tb.querySelectorAll('button').forEach(b => b.onclick = () => domainAction(b.dataset));
  tb.querySelectorAll('input.dm-sel').forEach(cb => cb.onchange = () => {
    if (cb.checked) sel[cb.dataset.id] = cb.dataset.name;
    else delete sel[cb.dataset.id];
    syncBatchBar();
  });
  $('dm-sel-all').onchange = () => {
    tb.querySelectorAll('input.dm-sel').forEach(cb => {
      cb.checked = $('dm-sel-all').checked;
      if (cb.checked) sel[cb.dataset.id] = cb.dataset.name;
      else delete sel[cb.dataset.id];
    });
    syncBatchBar();
  };
  syncBatchBar();
  renderPager($('dm-pager'), d.total, st, off => { st.offset = off; renderDomains(); });
}

/* ---------- 批量操作 ---------- */
function selectedIds() { return Object.keys(state.domains.selected || {}).map(Number).sort((a, b) => a - b); }
function syncBatchBar() {
  const n = selectedIds().length;
  $('dm-sel-count').textContent = n;
  $('dm-batch').hidden = n === 0;
  $('dm-sel-all').checked = n > 0 && document.querySelectorAll('input.dm-sel').length > 0 &&
    [...document.querySelectorAll('input.dm-sel')].every(cb => cb.checked);
}
function clearBatchSel() { state.domains.selected = {}; renderDomains(); }

function batchDo(op, extraBody, confirmHTML, okLabel, after) {
  const ids = selectedIds();
  if (!ids.length) { toast('请先勾选域名', 'warn'); return; }
  const n = ids.length;
  const run = async () => {
    try {
      const res = await api('domains/batch', { method: 'POST', body: JSON.stringify({ op, ids, ...extraBody }) });
      const f = (res.failed || []).length;
      toast(`批量操作完成：成功 ${res.ok_count}${f ? `，失败 ${f}` : ''}`, f ? 'warn' : 'success');
      clearBatchSel();
      if (after) after();
    } catch (e) { toast(e.message, 'error'); }
  };
  if (confirmHTML) {
    openModal(`批量${okLabel}（${n} 项）`, confirmHTML(n), run, '', okLabel);
  } else {
    run();
  }
}

$('dm-b-prio').onclick = () => {
  const ids = selectedIds();
  if (!ids.length) { toast('请先勾选域名', 'warn'); return; }
  openModal(`批量改优先级（${ids.length} 项）`,
    msel('bp', '新优先级', [['2', '高'], ['1', '中'], ['0', '低']]),
    async () => {
      const res = await api('domains/batch', { method: 'POST', body: JSON.stringify({ op: 'set_priority', ids, priority: +$('bp').value }) });
      toast(`已更新 ${res.ok_count} 项优先级`, 'success');
      clearBatchSel();
    });
};
$('dm-b-move').onclick = async () => {
  const gs = await api('groups');
  if (!gs.items.length) { toast('请先创建域名组', 'error'); return; }
  openModal('批量换组',
    msel('bm', '目标组', gs.items.map(g => [g.id, g.name])),
    async () => {
      const ids = selectedIds();
      if (!ids.length) throw new Error('请先勾选域名');
      const res = await api('domains/batch', { method: 'POST', body: JSON.stringify({ op: 'move_group', ids, group_id: +$('bm').value }) });
      toast(`已移动 ${res.ok_count} 项到新组`, 'success');
      clearBatchSel();
    });
};
$('dm-b-black').onclick = () => batchDo('blacklist', null,
  n => `<p>确定将选中的 <b>${n}</b> 个域名加入黑名单？加入后将不再进入待查询队列（可从黑名单视图移除恢复）。</p>`, '加入黑名单');
$('dm-b-del').onclick = () => batchDo('delete', null,
  n => `<p>确定删除选中的 <b>${n}</b> 个域名？该操作不可恢复（其查询明细与历史保留在库中）。</p>`, '删除');
$('dm-b-clear').onclick = clearBatchSel;

function domainAction(ds) {
  if (ds.act === 'del') {
    openModal('删除域名', `<p>确定删除 <b>${ds.name}</b>？该域名的查询明细与历史将失去关联主体（明细保留）。</p>`,
      async () => { await api('domains/' + ds.id, { method: 'DELETE' }); toast('已删除'); renderDomains(); }, '', '删除');
  } else if (ds.act === 'prio') {
    openModal('修改优先级', msel('mp', '优先级', [['2', '高'], ['1', '中'], ['0', '低']], ds.v),
      async () => { await api('domains/' + ds.id, { method: 'PATCH', body: JSON.stringify({ priority: +$('mp').value }) }); toast('已更新'); renderDomains(); });
  } else if (ds.act === 'move') {
    api('groups').then(gs => {
      openModal('换组', msel('mg', '目标组', gs.items.map(g => [g.id, g.name])),
        async () => { await api('domains/' + ds.id, { method: 'PATCH', body: JSON.stringify({ group_id: +$('mg').value }) }); toast('已换组'); renderDomains(); });
    });
  }
}

$('dm-new').onclick = async () => {
  const gs = await api('groups');
  const groupSel = gs.items.length
    ? msel('ng', '所属组', gs.items.map(g => [g.id, g.name]))
    : `<label class="mv">所属组<select id="ng"><option value="">（暂无分组）</option></select></label>`;
  openModal('新增域名',
    groupSel +
    `<div class="inline-create"><input id="ng-new" type="text" placeholder="或输入新组名，保存时自动创建">
      <button class="xs" id="ng-create" ${gs.items.length === 0 ? 'style="display:none"' : ''}>新建组</button></div>` +
    mv('nd', '域名（每行一条，可含 URL/端口，IP 会被拒绝）', 'textarea-placeholder', '', 'example.com\nwww.example.com'),
    async () => {
      // 内嵌建组：填了新组名则以新组为准
      const newName = $('ng-new') ? $('ng-new').value.trim() : '';
      let gid = +$('ng').value || 0;
      if (newName) {
        const res = await api('groups', { method: 'POST', body: JSON.stringify({ name: newName }) });
        gid = res.group.id;
        toast(`已创建组「${res.group.name}」`);
      }
      if (!gid) throw new Error('请选择所属组或填写新组名');
      const lines = $('nd').value.split('\n').map(s => s.trim()).filter(Boolean);
      if (!lines.length) throw new Error('请输入域名');
      const res = await api('domains', { method: 'POST', body: JSON.stringify({ group_id: gid, inputs: lines }) });
      toast(`新增 ${res.added}，重复 ${res.duplicates}${res.rejected.length ? '，拒绝 ' + res.rejected.length + '（IP/非法）' : ''}`);
      renderDomains();
    }, '', '导入');
  // 无分组时隐藏下拉，聚焦新建组输入框
  if (gs.items.length === 0) {
    const selRow = document.querySelector('#modal-body select#ng')?.closest('.mv');
    if (selRow) selRow.style.display = 'none';
    $('ng-create') && ($('ng-create').style.display = '');
  }
  const createBtn = $('ng-create');
  if (createBtn) createBtn.onclick = async () => {
    const name = $('ng-new').value.trim();
    if (!name) { toast('请输入组名', 'warn'); return; }
    try {
      const res = await api('groups', { method: 'POST', body: JSON.stringify({ name }) });
      const gs2 = await api('groups');
      const sel = $('ng');
      sel.innerHTML = gs2.items.map(g => `<option value="${g.id}">${esc(g.name)}</option>`).join('');
      sel.value = res.group.id;
      sel.closest('.mv').style.display = '';
      $('ng-new').value = '';
      createBtn.style.display = 'none';
      toast(res.existing ? `组「${res.group.name}」已存在，已选中` : `已创建组「${res.group.name}」`);
    } catch (e) { toast(e.message, 'error'); }
  };
};
/* 批量导入：双 Tab（粘贴多行 / CSV 文件）+ 模板下载 */
$('dm-import-btn').onclick = async () => {
  const gs = await api('groups');
  const groupOpts = gs.items.map(g => [g.id, g.name]);
  openModal('批量导入域名',
    `<div class="tabs">
       <button class="tab on" data-tab="paste">粘贴导入</button>
       <button class="tab" data-tab="file">CSV 文件</button>
     </div>
     <div class="tab-panel" data-panel="paste">` +
    (groupOpts.length ? msel('im-group', '默认所属组（导入行未指定 group 时使用）', groupOpts)
      : `<label class="mv">默认所属组<input id="im-group-name" type="text" placeholder="输入新组名（导入组列为空时使用）"></label>`) +
    mv('im-text', '域名列表（每行一条；或 CSV：domain,group,priority。# 开头与表头行自动跳过，priority 填 高/中/低 或 2/1/0）', 'textarea-placeholder', '', 'example.com,红队靶场,高\nwww.example.com,,中') +
    `</div>
     <div class="tab-panel" data-panel="file" hidden>
       <label class="mv">CSV 文件<input id="im-file" type="file" accept=".csv,.txt,.log"></label>
       <div class="hint"><a href="#" id="im-template">下载导入模板（含填写说明）</a></div>
       (groupOpts.length ? msel('imf-group', '默认所属组', groupOpts) : '')
     </div>`,
    async () => {
      const useFile = document.querySelector('.dialog [data-tab="file"]').classList.contains('on');
      let lines, groupId = 0, groupName = '';
      if (useFile) {
        const f = $('im-file').files[0];
        if (!f) throw new Error('请选择 CSV 文件');
        lines = splitCSVLines(await readFileAutoEncoding(f));
        const sel = $('imf-group');
        if (sel) groupId = +sel.value;
      } else {
        lines = $('im-text').value.split(/\r?\n/);
        if ($('im-group')) groupId = +$('im-group').value;
        else groupName = $('im-group-name').value.trim();
      }
      // 解析后统一走 CSV 通道（纯域名行 = 只有 domain 列）
      if (!groupId && groupName) {
        const res = await api('groups', { method: 'POST', body: JSON.stringify({ name: groupName }) });
        groupId = res.group.id;
      }
      lines = lines.map(l => l.trim()).filter(l => l && !l.startsWith('#'));
      const headerIdx = lines.findIndex((l, i) => i === 0 && /domain|域名/i.test(l) && /group|组|priority|优先级/i.test(l));
      if (headerIdx === 0) lines = lines.slice(1);
      if (!lines.length) throw new Error('没有可导入的内容');
      const body = { group_id: groupId, inputs: lines };
      const res = await api('domains', { method: 'POST', body: JSON.stringify(body) });
      const gc = (res.groups_created || []).length;
      toast(`新增 ${res.added}，重复 ${res.duplicates}` +
        (gc ? `，自动创建组 ${gc}` : '') +
        (res.rejected.length ? `，拒绝 ${res.rejected.length}（IP/非法）` : ''), res.added ? 'success' : 'warn');
      renderDomains();
    });
  // Tab 切换
  document.querySelectorAll('.dialog .tab').forEach(t => t.onclick = () => {
    document.querySelectorAll('.dialog .tab').forEach(x => x.classList.toggle('on', x === t));
    document.querySelectorAll('.dialog .tab-panel').forEach(pn => pn.hidden = pn.dataset.panel !== t.dataset.tab);
  });
  const tl = $('im-template');
  if (tl) tl.onclick = e => { e.preventDefault(); downloadCSV('domains/import-template'); };
};
['dm-group', 'dm-queried', 'dm-priority'].forEach(id => $(id).onchange = () => {
  state.domains.group = $('dm-group').value; state.domains.queried = $('dm-queried').value;
  state.domains.priority = $('dm-priority').value; state.domains.offset = 0; renderDomains();
});
let dmTimer;
$('dm-q').oninput = () => { clearTimeout(dmTimer); dmTimer = setTimeout(() => { state.domains.q = $('dm-q').value.trim(); state.domains.offset = 0; renderDomains(); }, 300); };
$('dm-reset').onclick = () => {
  Object.assign(state.domains, { group: '', queried: '', priority: '', q: '', offset: 0 });
  $('dm-group').value = ''; $('dm-queried').value = ''; $('dm-priority').value = ''; $('dm-q').value = '';
  renderDomains();
};
$('dm-export').onclick = () => downloadCSV('domains/export?' + new URLSearchParams(
  Object.entries({ group_id: state.domains.group, queried: state.domains.queried, priority: state.domains.priority, q: state.domains.q })
    .filter(([, v]) => v !== '')));

/* ---------- 资产视图（URL 归一化去重） ---------- */
async function renderAssets() {
  if (!$('as-group').options.length) await fillGroupSelect('as-group');
  const st = state.assets;
  const g = id => $(id).value.trim();
  const p = new URLSearchParams();
  if (g('as-group')) p.set('group_id', g('as-group'));
  if (g('as-domain')) p.set('domain', g('as-domain'));
  if (g('as-q')) p.set('q', g('as-q'));
  p.set('limit', st.limit); p.set('offset', st.offset);
  const d = await api('assets?' + p);
  $('as-count').textContent = `共 ${d.total} 条资产`;
  $('as-table').querySelector('tbody').innerHTML = (d.items || []).map(x => `<tr>
    <td>${esc(x.group_name || '-')}</td><td>${esc(x.domain)}</td>
    <td class="mono clip" title="${esc(x.url || '')}">${esc(x.url || '-')}</td>
    <td class="mono clip">${esc(x.host || '-')}</td>
    <td class="clip" title="${esc(x.title || '')}">${esc(x.title || '-')}</td>
    <td class="num">${x.status_code ?? '-'}</td>
    <td>${esc(x.licence || '-')}</td><td class="clip">${esc(x.unit || '-')}</td>
    <td class="mono">${esc(x.ip || '-')}</td><td class="num">${x.port ?? '-'}</td>
    <td>${esc(x.service_name || '-')}</td><td>${fmtCN(x.last_seen)}</td></tr>`).join('')
    || '<tr><td colspan="12" class="empty-row">暂无资产（需先完成查询）</td></tr>';
  renderPager($('as-pager'), d.total, st, off => { st.offset = off; renderAssets(); });
}
['as-group', 'as-domain', 'as-q'].forEach(id => {
  const el = $(id);
  const ev = el.tagName === 'SELECT' ? 'change' : 'input';
  el.addEventListener(ev, () => {
    clearTimeout(renderAssets._t);
    renderAssets._t = setTimeout(() => { state.assets.offset = 0; renderAssets(); }, 300);
  });
});
$('as-reset').onclick = () => { $('as-group').value = ''; $('as-domain').value = ''; $('as-q').value = ''; state.assets.offset = 0; renderAssets(); };
$('as-export').onclick = () => {
  const p = new URLSearchParams();
  const g = id => $(id).value.trim();
  if (g('as-group')) p.set('group_id', g('as-group'));
  if (g('as-domain')) p.set('domain', g('as-domain'));
  if (g('as-q')) p.set('q', g('as-q'));
  downloadCSV('assets/export?' + p);
};
bindPageSize('as-size', state.assets, renderAssets);

/* ---------- 其他资产（人工录入） ---------- */
async function renderOtherAssets() {
  if (!$('oa-group').options.length) await fillGroupSelect('oa-group');
  const st = state.other;
  const p = new URLSearchParams();
  if ($('oa-group').value) p.set('group_id', $('oa-group').value);
  if ($('oa-q').value.trim()) p.set('q', $('oa-q').value.trim());
  p.set('limit', st.limit); p.set('offset', st.offset);
  const d = await api('other-assets?' + p);
  $('oa-count').textContent = `共 ${d.total} 条`;
  state.other.selected = state.other.selected || {};
  const sel = state.other.selected;
  const tb = $('oa-table').querySelector('tbody');
  tb.innerHTML = (d.items || []).map(x => `<tr>
    <td><input type="checkbox" class="oa-sel" data-id="${x.id}" ${sel[x.id] ? 'checked' : ''}></td>
    <td>${esc(x.group_name || '-')}</td>
    <td class="mono clip" title="${esc(x.url)}">${esc(x.url)}</td>
    <td class="mono">${esc(x.host)}</td>
    <td>${fmtCN(x.first_seen)}</td><td>${fmtCN(x.last_seen)}</td>
    <td class="col-actions"><button class="xs danger" data-id="${x.id}">删除</button></td></tr>`).join('')
    || '<tr><td colspan="7" class="empty-row">暂无其他资产（人工录入/导入）</td></tr>';
  $('oa-table').querySelectorAll('button[data-id]').forEach(b => b.onclick = () =>
    openModal('删除其他资产', '<p>确定删除该条？</p>',
      async () => { await api('other-assets/' + b.dataset.id, { method: 'DELETE' }); toast('已删除'); renderOtherAssets(); }, '', '删除'));
  tb.querySelectorAll('input.oa-sel').forEach(cb => cb.onchange = () => {
    if (cb.checked) sel[cb.dataset.id] = true;
    else delete sel[cb.dataset.id];
    syncOaBatchBar();
  });
  $('oa-sel-all').onchange = () => {
    tb.querySelectorAll('input.oa-sel').forEach(cb => {
      cb.checked = $('oa-sel-all').checked;
      if (cb.checked) sel[cb.dataset.id] = true;
      else delete sel[cb.dataset.id];
    });
    syncOaBatchBar();
  };
  syncOaBatchBar();
  renderPager($('oa-pager'), d.total, st, off => { st.offset = off; renderOtherAssets(); });
}
function oaSelectedIds() { return Object.keys(state.other.selected || {}).map(Number).sort((a, b) => a - b); }
function syncOaBatchBar() {
  const n = oaSelectedIds().length;
  $('oa-sel-count').textContent = n;
  $('oa-batch').hidden = n === 0;
  const cbs = [...document.querySelectorAll('input.oa-sel')];
  $('oa-sel-all').checked = n > 0 && cbs.length > 0 && cbs.every(cb => cb.checked);
}
$('oa-b-del').onclick = () => {
  const ids = oaSelectedIds();
  if (!ids.length) { toast('请先勾选条目', 'warn'); return; }
  openModal(`批量删除（${ids.length} 项）`, `<p>确定删除选中的 <b>${ids.length}</b> 条其他资产？该操作不可恢复。</p>`,
    async () => {
      const res = await api('other-assets/batch-delete', { method: 'POST', body: JSON.stringify({ ids }) });
      const f = (res.failed || []).length;
      toast(`已删除 ${res.ok_count} 条${f ? `，失败 ${f}` : ''}`, f ? 'warn' : 'success');
      state.other.selected = {};
      renderOtherAssets();
    }, '', '删除');
};
$('oa-b-clear').onclick = () => { state.other.selected = {}; renderOtherAssets(); };
['oa-group', 'oa-q'].forEach(id => {
  const el = $(id);
  const ev = el.tagName === 'SELECT' ? 'change' : 'input';
  el.addEventListener(ev, () => {
    clearTimeout(renderOtherAssets._t);
    renderOtherAssets._t = setTimeout(() => { state.other.offset = 0; renderOtherAssets(); }, 300);
  });
});
$('oa-reset').onclick = () => { $('oa-group').value = ''; $('oa-q').value = ''; state.other.offset = 0; renderOtherAssets(); };
bindPageSize('oa-size', state.other, renderOtherAssets);
$('oa-new').onclick = async () => {
  const gs = await api('groups');
  if (!gs.items.length) { toast('请先创建域名组', 'error'); return; }
  openModal('新增其他资产',
    msel('oa-ng', '所属组', gs.items.map(g => [g.id, g.name])) +
    mv('oa-nurl', 'URL（纯网址，如 https://www.yzrc.net/company/x.html）', 'text', '', 'https://example.com/path/'),
    async () => {
      const res = await api('other-assets', { method: 'POST', body: JSON.stringify({ group_id: +$('oa-ng').value, inputs: [$('oa-nurl').value.trim()] }) });
      toast(`新增 ${res.added}${res.rejected.length ? '，拒绝 ' + res.rejected.length + '（格式无效）' : ''}`, 'success');
      renderOtherAssets();
    });
};
$('oa-import').onclick = async () => {
  const gs = await api('groups');
  if (!gs.items.length) { toast('请先创建域名组', 'error'); return; }
  openModal('批量导入其他资产',
    `<div class="tabs">
       <button class="tab on" data-tab="paste">粘贴导入</button>
       <button class="tab" data-tab="file">txt/csv 文件</button>
     </div>
     <div class="tab-panel" data-panel="paste">` +
    msel('oa-ig', '所属组', gs.items.map(g => [g.id, g.name])) +
    mv('oa-itext', 'URL 列表（每行一条纯网址）', 'textarea-placeholder', '', 'https://www.yzrc.net/company/c_show-id_2101847448.html\nhttp://dicht.luskan.familyds.net:8096/web/index.html') +
    `</div>
     <div class="tab-panel" data-panel="file" hidden>
       <label class="mv">txt/csv 文件<input id="oa-ifile" type="file" accept=".txt,.csv,.log"></label>` +
    msel('oa-igf', '所属组（导入行归属）', gs.items.map(g => [g.id, g.name])) +
    `<div class="hint">每行一条纯网址；# 开头与空行自动跳过；自动识别 UTF-8/GBK 编码</div>
     </div>`,
    async () => {
      const useFile = document.querySelector('.dialog [data-tab="file"]').classList.contains('on');
      let lines;
      let groupId;
      if (useFile) {
        const f = $('oa-ifile').files[0];
        if (!f) throw new Error('请选择 txt/csv 文件');
        groupId = +$('oa-igf').value;
        lines = splitCSVLines(await readFileAutoEncoding(f));
      } else {
        groupId = +$('oa-ig').value;
        lines = $('oa-itext').value.split(/\r?\n/);
      }
      if (!groupId) throw new Error('请选择所属组');
      lines = lines.map(l => l.trim()).filter(l => l && !l.startsWith('#'));
      if (!lines.length) throw new Error('没有可导入的内容');
      const res = await api('other-assets', { method: 'POST', body: JSON.stringify({ group_id: groupId, inputs: lines }) });
      toast(`新增 ${res.added}，重复 ${res.duplicates}${res.rejected.length ? '，拒绝 ' + res.rejected.length + '（格式无效）' : ''}`, res.added ? 'success' : 'warn');
      renderOtherAssets();
    });
  document.querySelectorAll('.dialog .tab').forEach(t => t.onclick = () => {
    document.querySelectorAll('.dialog .tab').forEach(x => x.classList.toggle('on', x === t));
    document.querySelectorAll('.dialog .tab-panel').forEach(pn => pn.hidden = pn.dataset.panel !== t.dataset.tab);
  });
};
$('oa-export').onclick = () => {
  const p = new URLSearchParams();
  if ($('oa-group').value) p.set('group_id', $('oa-group').value);
  if ($('oa-q').value.trim()) p.set('q', $('oa-q').value.trim());
  downloadCSV('other-assets/export?' + p);
};

/* ---------- MCP 接入 ---------- */
async function renderMCP() {
  const cfg = await api('mcp/config');
  $('mcp-json').textContent = JSON.stringify(cfg.access_json, null, 2);
  $('mcp-copy').onclick = async () => {
    try { await navigator.clipboard.writeText(JSON.stringify(cfg.access_json, null, 2)); toast('已复制到剪贴板', 'success'); }
    catch (e) { toast('复制失败: ' + e.message, 'error'); }
  };
}
$('mcp-reset').onclick = () => {
  openModal('重置 MCP Token', '<p>确定重置？重置后所有已配置的 AI 客户端需要更新 token 才能继续访问。</p>',
    async () => {
      const res = await api('mcp/token/reset', { method: 'POST' });
      toast('Token 已重置', 'success');
      renderMCP();
    }, '', '重置');
};

/* ---------- 资源线索 ---------- */
async function renderLinks() {
  if (!$('lk-group').options.length) await fillGroupSelect('lk-group');
  const st = state.links;
  const g = id => $(id).value.trim();
  const p = new URLSearchParams();
  if (g('lk-group')) p.set('group_id', g('lk-group'));
  if (g('lk-category')) p.set('category', g('lk-category'));
  if (g('lk-inner')) p.set('inner', g('lk-inner') === 'none' ? 'null' : g('lk-inner'));
  if (g('lk-q')) p.set('q', g('lk-q'));
  p.set('limit', st.limit); p.set('offset', st.offset);
  const d = await api('links?' + p);
  $('lk-count').textContent = `共 ${d.total} 条线索`;
  const INNER_TAG = { 0: ['bad', '站外'], 1: ['ok', '站内'] };
  const tb = $('lk-table').querySelector('tbody');
  state.links.selected = state.links.selected || {};
  const sel = state.links.selected;
  tb.innerHTML = (d.items || []).map(x => {
    const [cls, txt] = x.is_inner == null ? ['neutral', '未知'] : (INNER_TAG[x.is_inner] || ['neutral', x.is_inner]);
    const catCls = (x.category === 'iframe' || x.category === 'script') ? 'warn' : '';
    return `<tr><td><input type="checkbox" class="lk-sel" data-id="${x.id}" ${sel[x.id] ? 'checked' : ''}></td><td>${esc(x.group_name || '-')}</td><td>${esc(x.domain)}</td>
      <td class="clip" title="${esc(x.source_url || '')}">${esc(x.source_url || '-')}</td>
      <td><span class="tag ${catCls || 'neutral'}">${esc(x.category)}</span></td>
      <td class="mono clip" title="${esc(x.url)}">${esc(x.url)}</td>
      <td><span class="tag ${cls}">${txt}</span></td>
      <td>${fmtCN(x.first_seen)}</td><td>${fmtCN(x.last_seen)}</td></tr>`;
  }).join('') || '<tr><td colspan="9" class="empty-row">暂无资源线索（需先完成 Quake 查询产生归档）</td></tr>';
  tb.querySelectorAll('input.lk-sel').forEach(cb => cb.onchange = () => {
    if (cb.checked) sel[cb.dataset.id] = true;
    else delete sel[cb.dataset.id];
    syncLkBatchBar();
  });
  $('lk-sel-all').onchange = () => {
    tb.querySelectorAll('input.lk-sel').forEach(cb => {
      cb.checked = $('lk-sel-all').checked;
      if (cb.checked) sel[cb.dataset.id] = true;
      else delete sel[cb.dataset.id];
    });
    syncLkBatchBar();
  };
  syncLkBatchBar();
  renderPager($('lk-pager'), d.total, st, off => { st.offset = off; renderLinks(); });
}
function lkSelectedIds() { return Object.keys(state.links.selected || {}).map(Number).sort((a, b) => a - b); }
function syncLkBatchBar() {
  const n = lkSelectedIds().length;
  $('lk-sel-count').textContent = n;
  $('lk-batch').hidden = n === 0;
  const cbs = [...document.querySelectorAll('input.lk-sel')];
  $('lk-sel-all').checked = n > 0 && cbs.length > 0 && cbs.every(cb => cb.checked);
}
$('lk-b-del').onclick = () => {
  const ids = lkSelectedIds();
  if (!ids.length) { toast('请先勾选条目', 'warn'); return; }
  openModal(`批量删除（${ids.length} 项）`, `<p>确定删除选中的 <b>${ids.length}</b> 条资源线索？该操作不可恢复（下次 Quake 扫描可能重新入库）。</p>`,
    async () => {
      const res = await api('links/batch-delete', { method: 'POST', body: JSON.stringify({ ids }) });
      const f = (res.failed || []).length;
      toast(`已删除 ${res.ok_count} 条${f ? `，失败 ${f}` : ''}`, f ? 'warn' : 'success');
      state.links.selected = {};
      renderLinks();
    }, '', '删除');
};
$('lk-b-clear').onclick = () => { state.links.selected = {}; renderLinks(); };
['lk-group', 'lk-category', 'lk-inner', 'lk-q'].forEach(id => {
  const el = $(id);
  const ev = el.tagName === 'SELECT' ? 'change' : 'input';
  el.addEventListener(ev, () => {
    clearTimeout(renderLinks._t);
    renderLinks._t = setTimeout(() => { state.links.offset = 0; renderLinks(); }, 300);
  });
});
$('lk-reset').onclick = () => {
  $('lk-group').value = ''; $('lk-category').value = ''; $('lk-inner').value = ''; $('lk-q').value = '';
  state.links.offset = 0; renderLinks();
};
$('lk-export').onclick = () => {
  const g = id => $(id).value.trim();
  const p = new URLSearchParams();
  if (g('lk-group')) p.set('group_id', g('lk-group'));
  if (g('lk-category')) p.set('category', g('lk-category'));
  if (g('lk-inner')) p.set('inner', g('lk-inner') === 'none' ? 'null' : g('lk-inner'));
  if (g('lk-q')) p.set('q', g('lk-q'));
  downloadCSV('links/export?' + p);
};
bindPageSize('lk-size', state.links, renderLinks);

/* ---------- 查询结果 ---------- */
function resultParams() {
  const g = id => $(id).value.trim();
  const p = new URLSearchParams();
  if (g('rs-group')) p.set('group_id', g('rs-group'));
  const map = { ip: 'ip', port: 'port', service: 'service', code: 'status_code',
    country: 'country', province: 'province', q: 'q' };
  for (const [el, param] of Object.entries(map)) {
    const v = g('rs-' + el);
    if (v !== '') p.set(param, v);
  }
  // 日期控件为北京时间：转 UTC ISO（当日 00:00 起 / 23:59:59 止）
  if (g('rs-from')) p.set('from', localToUTC(g('rs-from') + 'T00:00'));
  if (g('rs-to')) p.set('to', localToUTC(g('rs-to') + 'T23:59'));
  return p;
}

function historyParams() {
  const g = id => $(id).value.trim();
  const p = new URLSearchParams();
  if (g('hi-group')) p.set('group_id', g('hi-group'));
  const map = { platform: 'platform', status: 'status', key: 'key_id', errkw: 'error_kw', q: 'q' };
  for (const [el, param] of Object.entries(map)) {
    const v = g('hi-' + el);
    if (v !== '') p.set(param, v);
  }
  if (g('hi-from')) p.set('from', localToUTC(g('hi-from') + 'T00:00'));
  if (g('hi-to')) p.set('to', localToUTC(g('hi-to') + 'T23:59'));
  return p;
}

async function renderResults() {
  if (!$('rs-group').options.length) await fillGroupSelect('rs-group');
  const st = state.results;
  const p = resultParams();
  p.set('limit', st.limit); p.set('offset', st.offset);
  const d = await api('results?' + p);
  $('rs-count').textContent = `共 ${d.total} 条`;
  $('rs-table').querySelector('tbody').innerHTML = (d.items || []).map(x => `<tr>
    <td class="mono clip" title="${esc(x.url || '')}">${esc(x.url || '-')}</td>
    <td>${esc(x.group_name || '-')}</td><td>${esc(x.domain_name)}</td>
    <td>${esc(x.host || '-')}</td><td class="mono">${esc(x.ip || '-')}</td>
    <td class="num">${x.port ?? '-'}</td><td>${esc(x.service_name || '-')}</td>
    <td class="num">${x.status_code ?? '-'}</td>
    <td class="clip" title="${esc(x.title || '')}">${esc(x.title || '-')}</td>
    <td>${esc(x.licence || '-')}</td><td class="clip">${esc(x.unit || '-')}</td>
    <td>${esc(x.province_cn || '-')}</td><td class="num">${x.history_id ?? '-'}</td></tr>`).join('')
    || '<tr><td colspan="13" class="empty-row">暂无查询结果</td></tr>';
  renderPager($('rs-pager'), d.total, st, off => { st.offset = off; renderResults(); });
}
['rs-group', 'rs-q', 'rs-ip', 'rs-port', 'rs-service', 'rs-code', 'rs-country', 'rs-province', 'rs-from', 'rs-to'].forEach(id => {
  const el = $(id);
  if (!el) return;
  const ev = el.tagName === 'SELECT' || el.type === 'date' ? 'change' : 'input';
  el.addEventListener(ev, () => {
    clearTimeout(renderResults._t);
    renderResults._t = setTimeout(() => { state.results.offset = 0; renderResults(); }, 300);
  });
});
$('rs-reset').onclick = () => {
  ['rs-group', 'rs-q', 'rs-ip', 'rs-port', 'rs-service', 'rs-code', 'rs-country', 'rs-province', 'rs-from', 'rs-to'].forEach(id => { if ($(id)) $(id).value = ''; });
  state.results.offset = 0;
  renderResults();
};
$('rs-export').onclick = () => downloadCSV('results/export?' + resultParams());

/* ---------- 查询历史 ---------- */
async function renderHistory() {
  if (!$('hi-key').options.length) await fillHistoryKeys();
  if (!$('hi-group').options.length) await fillGroupSelect('hi-group');
  const st = state.history;
  const p = historyParams();
  p.set('limit', st.limit); p.set('offset', st.offset);
  const d = await api('history?' + p);
  $('hi-count').textContent = `共 ${d.total} 条`;
  const tb = $('hi-table').querySelector('tbody');
  tb.innerHTML = (d.items || []).map(x => {
    const [cls, txt] = HIST_STATUS[x.status] || ['', x.status];
    const err = x.error || x.remark || '';
    return `<tr><td>${esc(x.group_name || '-')}</td><td>${esc(x.domain_name)}</td><td><span class="tag ${cls}">${txt}</span></td>
      <td class="num">${x.reported_total ?? '-'}</td><td class="num">${x.fetched_count}</td><td class="num">${x.cost ?? '-'}</td>
      <td class="clip" title="Key #${x.key_id ?? '-'}">${esc(x.key_name || (x.key_id != null ? '#' + x.key_id : '-'))}</td><td class="clip" title="${esc(err)}">${esc(err || '-')}</td>
      <td class="col-actions">${x.raw_path ? `<button class="xs" data-raw="${x.id}" title="${x.raw_size ? (x.raw_size / 1024).toFixed(1) + ' KB，SHA-256 校验完整' : ''}">原始 JSON</button>` : '-'}</td>
      <td>${fmtCN(x.started_at)}</td></tr>`;
  }).join('') || '<tr><td colspan="10" class="empty-row">暂无查询历史</td></tr>';
  tb.querySelectorAll('button[data-raw]').forEach(b => b.onclick = () =>
    downloadRaw(b.dataset.raw));
  renderPager($('hi-pager'), d.total, st, off => { st.offset = off; renderHistory(); });
}

/* 原始响应归档下载（gzip 流式保存） */
async function downloadRaw(id) {
  try {
    const h = {};
    const k = localStorage.getItem(CRED_KEY);
    if (k) h['Authorization'] = 'Bearer ' + k;
    const r = await fetch(`/api/history/${id}/raw`, { headers: h });
    if (r.status === 401) { openCred(); return; }
    if (!r.ok) { const d = await r.json().catch(() => ({})); throw new Error(d.error || ('HTTP ' + r.status)); }
    const blob = await r.blob();
    const cd = r.headers.get('Content-Disposition') || '';
    const m = cd.match(/filename="([^"]+)"/);
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = m ? m[1] : `raw-${id}.json.gz`;
    a.click();
    URL.revokeObjectURL(a.href);
    toast('原始 JSON 已下载（gzip，解压后查看）');
  } catch (e) { toast('下载失败: ' + e.message, 'error'); }
}
async function fillGroupSelect(selId) {
  const sel = $(selId);
  try {
    const gs = await api('groups');
    sel.innerHTML = '<option value="">全部组</option>' + (gs.items || []).map(g => `<option value="${g.id}">${esc(g.name)}</option>`).join('');
  } catch (e) {
    sel.innerHTML = '<option value="">全部组</option>';
  }
  const cur = sel.dataset.cur || '';
  if (cur) sel.value = cur;
}
async function fillHistoryKeys() {
  const sel = $('hi-key');
  try {
    const ks = await api('keys');
    sel.innerHTML = '<option value="">全部 Key</option>' + (ks.items || []).map(k => `<option value="${k.id}">${esc(k.name)}（${esc(k.platform)}）</option>`).join('');
  } catch (e) {
    sel.innerHTML = '<option value="">全部 Key</option>';
  }
}
['hi-group', 'hi-q', 'hi-platform', 'hi-status', 'hi-key', 'hi-errkw', 'hi-from', 'hi-to'].forEach(id => {
  const el = $(id);
  if (!el) return;
  const ev = el.tagName === 'SELECT' || el.type === 'date' ? 'change' : 'input';
  el.addEventListener(ev, () => {
    clearTimeout(renderHistory._t);
    renderHistory._t = setTimeout(() => { state.history.offset = 0; renderHistory(); }, 300);
  });
});
$('hi-reset').onclick = () => {
  ['hi-group', 'hi-q', 'hi-platform', 'hi-status', 'hi-key', 'hi-errkw', 'hi-from', 'hi-to'].forEach(id => { if ($(id)) $(id).value = ''; });
  state.history.offset = 0;
  renderHistory();
};
$('hi-export').onclick = () => downloadCSV('history/export?' + historyParams());

/* ---------- 任务与调度 ---------- */
async function renderTasks() {
  const [ts, scs, gs, ps] = await Promise.all([api('tasks'), api('schedules'), api('groups'), api('policy')]);
  const tb = $('tk-table').querySelector('tbody');
  tb.innerHTML = (ts.items || []).map(t => `<tr>
    <td class="num">${t.id}</td><td>${esc(t.group_name)}</td><td class="num">${t.policy_id ?? '默认'}</td>
    <td class="col-actions">
      <button class="xs primary" data-act="run" data-id="${t.id}">立即执行</button>
      <button class="xs danger" data-act="del" data-id="${t.id}">删除</button></td></tr>`).join('')
    || '<tr><td colspan="4" class="empty-row">暂无任务</td></tr>';
  tb.querySelectorAll('button').forEach(b => b.onclick = async () => {
    if (b.dataset.act === 'del') {
      openModal('删除任务', '<p>确定删除该任务？关联调度将一并删除。</p>',
        async () => { await api('tasks/' + b.dataset.id, { method: 'DELETE' }); toast('已删除'); renderTasks(); }, '', '删除');
    } else {
      b.disabled = true; b.textContent = '执行中…';
      try {
        const res = await api(`tasks/${b.dataset.id}/run`, { method: 'POST', body: JSON.stringify({}) });
        toast(`扫描完成：尝试 ${res.domains} 个域名，入库 ${res.fetched} 条` +
          (res.skipped ? `，跳过 ${res.skipped}` : '') + (res.oversize.length ? `，超大域名 ${res.oversize.length}` : ''), 'success');
      } catch (e) { toast(e.message, 'error'); }
      b.disabled = false; b.textContent = '立即执行';
      renderTasks();
    }
  });
  const SCHED_STATUS = { 0: ['neutral', '待执行'], 1: ['warn', '执行中'], 2: ['ok', '已完成'], 3: ['bad', '失败'] };
  const sb = $('sc-table').querySelector('tbody');
  sb.innerHTML = (scs.items || []).map(s => {
    const [cls, txt] = SCHED_STATUS[s.status] || ['', s.status];
    return `<tr><td>${esc(s.task_name)}</td><td class="num">${s.task_id}</td><td>${esc(s.group_name || '-')}</td>
      <td>${s.run_at ? fmtCN(s.run_at) + ' <span class="note">(北京时间)</span>' : '一次性已完成'}</td><td class="num">${s.interval_days}</td>
      <td><span class="tag ${cls}">${txt}</span></td>
      <td class="col-actions">
        <button class="xs" data-act="edit" data-id="${s.id}" data-name="${esc(s.task_name)}" data-int="${s.interval_days}" data-remark="${esc(s.remark || '')}">编辑</button>
        <button class="xs danger" data-act="del" data-id="${s.id}">删除</button></td></tr>`;
  }).join('') || '<tr><td colspan="7" class="empty-row">暂无调度</td></tr>';
  sb.querySelectorAll('button').forEach(b => b.onclick = () => {
    if (b.dataset.act === 'del') {
      openModal('删除调度', '<p>确定删除该调度？</p>', async () => { await api('schedules/' + b.dataset.id, { method: 'DELETE' }); toast('已删除'); renderTasks(); }, '', '删除');
    } else {
      openModal('编辑调度',
        mv('se-name', '调度名', 'text', b.dataset.name) + mv('se-int', '周期（天，0=一次性）', 'number', b.dataset.int),
        async () => {
          await api('schedules/' + b.dataset.id, { method: 'PATCH', body: JSON.stringify({ task_name: $('se-name').value.trim(), interval_days: +$('se-int').value }) });
          toast('已更新：run_at 按当前时间 + 周期重新起算'); renderTasks();
        });
    }
  });

  $('tk-new').onclick = () => {
    if (!gs.items.length) { toast('请先创建域名组', 'error'); return; }
    openModal('新建任务', msel('nt', '扫描的组', gs.items.map(g => [g.id, g.name])),
      async () => { await api('tasks', { method: 'POST', body: JSON.stringify({ group_id: +$('nt').value }) }); toast('已创建'); renderTasks(); });
  };
  $('sc-new').onclick = () => {
    if (!ts.items.length) { toast('请先创建任务', 'error'); return; }
    openModal('新建调度',
      mv('ns-name', '调度名', 'text', '', '每周扫红队靶场') +
      msel('ns-task', '任务', ts.items.map(t => [t.id, `#${t.id} ${t.group_name}`])) +
      `<label class="mv">下次执行（北京时间）<input id="ns-run" type="datetime-local" step="60" value="${defaultRunLocal()}">
        <span class="hint">留空 = 保存后立即到期执行；控件为北京时间（UTC+8），内部自动转换为 UTC 存储</span></label>` +
      mv('ns-int', '周期（天，0=一次性）', 'number', '0'),
      async () => {
        const runAt = localToUTC($('ns-run').value);
        await api('schedules', { method: 'POST', body: JSON.stringify({ task_id: +$('ns-task').value, task_name: $('ns-name').value.trim(), run_at: runAt, interval_days: +$('ns-int').value }) });
        toast('已创建'); renderTasks();
      });
  };
  void ps;
}

/* ---------- API Key ---------- */
async function renderKeys() {
  const ks = await api('keys');
  const tb = $('ky-table').querySelector('tbody');
  tb.innerHTML = (ks.items || []).map(k => `<tr>
    <td>${esc(k.name)}</td>
    <td><span class="tag ${k.platform === 'quake' ? 'ok' : 'warn'}">${esc(k.platform)}</span></td>
    <td class="mono clip" data-token="${esc(k.token)}" title="点击显隐">${maskToken(k.token)}</td>
    <td class="num">${k.sort_order}</td>
    <td><span class="tag ${k.enabled ? 'ok' : 'neutral'}">${k.enabled ? '启用' : '停用'}</span></td>
    <td class="num">${k.max_credit ?? '不限'}</td><td class="num">${k.used_credit}</td>
    <td class="num" data-credit="${k.id}">-</td>
    <td class="col-actions">
      <button class="xs" data-act="credit" data-id="${k.id}">查余额</button>
      <button class="xs" data-act="edit" data-id="${k.id}" data-name="${esc(k.name)}" data-platform="${esc(k.platform)}" data-max="${k.max_credit ?? ''}" data-sort="${k.sort_order}" data-en="${k.enabled}">编辑</button>
      <button class="xs" data-act="reset" data-id="${k.id}">清零已耗</button>
      <button class="xs danger" data-act="del" data-id="${k.id}">删除</button></td></tr>`).join('')
    || '<tr><td colspan="8" class="empty-row">暂无 Key，点击「新增 Key」添加 Quake 凭证</td></tr>';
  tb.querySelectorAll('td[data-token]').forEach(td => td.onclick = () => {
    const t = td.dataset.token; td.textContent = td.textContent.includes('…') ? t : maskToken(t);
  });
  tb.querySelectorAll('button').forEach(b => b.onclick = async () => {
    const id = b.dataset.id;
    if (b.dataset.act === 'credit') {
      b.disabled = true;
      try {
        const c = await api(`keys/${id}/credit`);
        const cell = tb.querySelector(`[data-credit="${id}"]`);
        cell.textContent = c.primary + c.secondary;
        cell.title = c.quota_text || '';
      } catch (e) { toast(e.message, 'error'); }
      b.disabled = false;
    } else if (b.dataset.act === 'del') {
      openModal('删除 Key', '<p>确定删除该 Key？</p>', async () => { await api('keys/' + id, { method: 'DELETE' }); toast('已删除'); renderKeys(); }, '', '删除');
    } else if (b.dataset.act === 'reset') {
      openModal('清零已耗', '<p>确定将该 Key 的已耗积分清零？用于周期性重置。</p>',
        async () => { await api(`keys/${id}/reset-used`, { method: 'POST' }); toast('已清零'); renderKeys(); }, '', '确认');
    } else {
      openModal('编辑 Key',
        mv('ke-name', '名称', 'text', b.dataset.name) +
        mv('ke-token', 'Token（留空 = 不修改）', 'password') +
        mv('ke-platform', '平台', 'text', b.dataset.platform) +
        mv('ke-max', '积分上限（留空=不限）', 'number', b.dataset.max) +
        mv('ke-sort', '使用顺序（越小越靠前）', 'number', b.dataset.sort) +
        mchk('ke-en', '启用', b.dataset.en === '1'),
        async () => {
          const body = {
            name: $('ke-name').value.trim(),
            platform: $('ke-platform').value.trim() || 'quake',
            sort_order: +$('ke-sort').value,
            enabled: $('ke-en').checked ? 1 : 0,
          };
          const tk = $('ke-token').value.trim();
          if (tk) body.token = tk;
          const mv2 = $('ke-max').value.trim();
          body.max_credit = mv2 === '' ? null : +mv2;
          await api('keys/' + id, { method: 'PATCH', body: JSON.stringify(body) });
          toast('已更新'); renderKeys();
        });
    }
  });
}
function maskToken(t) { return t.length > 10 ? t.slice(0, 8) + '…' : '…'; }
$('ky-new').onclick = () => {
  openModal('新增 API Key',
    mv('nk-name', '名称', 'text', '', '主 Key') + mv('nk-token', 'Token（X-QuakeToken）', 'password') +
    mv('nk-platform', '平台', 'text', 'quake') + mv('nk-sort', '使用顺序', 'number', '0') +
    mv('nk-max', '积分上限（留空=不限）', 'number'),
    async () => {
      if (!$('nk-token').value.trim()) throw new Error('Token 不能为空');
      const maxV = $('nk-max').value.trim();
      const body = {
        name: $('nk-name').value.trim(), token: $('nk-token').value.trim(), platform: $('nk-platform').value.trim() || 'quake',
        sort_order: +$('nk-sort').value, enabled: 1, max_credit: maxV === '' ? null : +maxV,
      };
      const res = await api('keys', { method: 'POST', body: JSON.stringify(body) });
      toast(res.credit_valid ? '已保存，余额校验通过' : '已保存，但余额校验失败（Token 可能无效）', res.credit_valid ? 'success' : 'warn');
      renderKeys();
    });
};
$('ky-credit-all').onclick = async () => {
  toast('正在批量查询余额…');
  try {
    const res = await api('keys/credit');
    res.items.forEach(it => {
      const cell = document.querySelector(`[data-credit="${it.id}"]`);
      if (cell) {
        cell.textContent = it.valid ? (it.credit.primary + it.credit.secondary) : '失败';
        cell.title = it.credit && it.credit.quota_text || '';
      }
    });
    toast('余额查询完成');
  } catch (e) { toast(e.message, 'error'); }
};

/* ---------- 黑名单 ---------- */
state.blacklist = { q: '', selected: {} };

async function renderBlacklist() {
  const sel = state.blacklist.selected;
  const p = new URLSearchParams();
  if (state.blacklist.q) p.set('q', state.blacklist.q);
  const d = await api('blacklist?' + p);
  $('bl-count').textContent = `共 ${d.total} 条`;
  const tb = $('bl-table').querySelector('tbody');
  tb.innerHTML = (d.items || []).map(b => `<tr>
    <td><input type="checkbox" class="bl-sel" data-id="${b.id}" data-name="${esc(b.value)}" ${sel[b.id] ? 'checked' : ''}></td>
    <td class="mono">${esc(b.value)}</td><td>${fmtCN(b.created_at)}</td>
    <td class="col-actions"><button class="xs danger" data-id="${b.id}">删除</button></td></tr>`).join('')
    || '<tr><td colspan="4" class="empty-row">黑名单为空（仅精确域名匹配，可含未入库域名）</td></tr>';
  tb.querySelectorAll('button[data-id]').forEach(b => b.onclick = () =>
    openModal('删除黑名单', '<p>确定从黑名单移除？移除后域名回到待查询范围。</p>',
      async () => { await api('blacklist/' + b.dataset.id, { method: 'DELETE' }); toast('已移除'); renderBlacklist(); }, '', '移除'));
  tb.querySelectorAll('input.bl-sel').forEach(cb => cb.onchange = () => {
    if (cb.checked) sel[cb.dataset.id] = cb.dataset.name;
    else delete sel[cb.dataset.id];
    syncBlBatchBar();
  });
  $('bl-sel-all').onchange = () => {
    tb.querySelectorAll('input.bl-sel').forEach(cb => {
      cb.checked = $('bl-sel-all').checked;
      if (cb.checked) sel[cb.dataset.id] = cb.dataset.name;
      else delete sel[cb.dataset.id];
    });
    syncBlBatchBar();
  };
  syncBlBatchBar();
}

function blSelectedIds() { return Object.keys(state.blacklist.selected || {}).map(Number).sort((a, b) => a - b); }
function syncBlBatchBar() {
  const n = blSelectedIds().length;
  $('bl-sel-count').textContent = n;
  $('bl-batch').hidden = n === 0;
  const cbs = [...document.querySelectorAll('input.bl-sel')];
  $('bl-sel-all').checked = n > 0 && cbs.length > 0 && cbs.every(cb => cb.checked);
}
function clearBlSel() { state.blacklist.selected = {}; renderBlacklist(); }

$('bl-b-remove').onclick = () => {
  const ids = blSelectedIds();
  if (!ids.length) { toast('请先勾选条目', 'warn'); return; }
  openModal(`批量解除黑名单（${ids.length} 项）`,
    `<p>确定解除选中的 <b>${ids.length}</b> 条黑名单？解除后对应域名回到待查询范围（已查询的不受影响）。</p>`,
    async () => {
      const res = await api('blacklist/batch', { method: 'POST', body: JSON.stringify({ op: 'delete', ids }) });
      const f = (res.failed || []).length;
      toast(`已解除 ${res.ok_count} 条${f ? `，失败 ${f}` : ''}`, f ? 'warn' : 'success');
      clearBlSel();
    }, '', '解除');
};
$('bl-b-export').onclick = () => {
  const sel = state.blacklist.selected;
  const rows = Object.entries(sel).map(([, name]) => name);
  if (!rows.length) { toast('请先勾选条目', 'warn'); return; }
  // 选中项直接在前端拼 CSV（数据已在页面内）
  const blob = new Blob(['\ufeff' + 'value\n' + rows.join('\n') + '\n'], { type: 'text/csv;charset=utf-8' });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = 'blacklist-selected.csv';
  a.click();
  URL.revokeObjectURL(a.href);
};
$('bl-b-clear').onclick = clearBlSel;

let blTimer;
$('bl-q').oninput = () => { clearTimeout(blTimer); blTimer = setTimeout(() => { state.blacklist.q = $('bl-q').value.trim(); renderBlacklist(); }, 300); };
$('bl-reset').onclick = () => { state.blacklist.q = ''; $('bl-q').value = ''; renderBlacklist(); };

$('bl-new').onclick = () => {
  openModal('添加黑名单', mv('nb', '域名（精确匹配）', 'text', '', 'bad.example.com'),
    async () => {
      const res = await api('blacklist', { method: 'POST', body: JSON.stringify({ value: $('nb').value.trim() }) });
      toast(res.existing ? '已存在' : '已添加'); renderBlacklist();
    });
};
$('bl-export').onclick = () => downloadCSV('blacklist/export' + (state.blacklist.q ? '?q=' + encodeURIComponent(state.blacklist.q) : ''));
$('bl-clear').onclick = () => {
  openModal('清空黑名单',
    `<p>确定<b style="color:var(--bad)">清空全部</b>黑名单？解除后所有被过滤的域名将回到待查询范围。</p>`,
    async () => {
      const res = await api('blacklist/clear', { method: 'POST' });
      toast(`已清空 ${res.deleted} 条`, 'success');
      state.blacklist.selected = {};
      renderBlacklist();
    }, '', '全部解除');
};

/* ---------- 扫描策略 ---------- */
async function renderPolicy() {
  const p = await api('policy');
  $('pl-window').value = p.window_days ?? '';
  $('pl-page').value = p.page_size;
  $('pl-maxp').value = p.max_pages;
  $('pl-enabled').checked = !!p.enabled;
}
$('pl-save').onclick = async () => {
  const wv = $('pl-window').value.trim();
  const body = {
    window_days: wv === '' ? null : +wv,
    page_size: +$('pl-page').value, max_pages: +$('pl-maxp').value,
    enabled: $('pl-enabled').checked ? 1 : 0,
  };
  try {
    const p = await api('policy/' + (await api('policy')).id, { method: 'PATCH', body: JSON.stringify(body) });
    toast('策略已保存'); renderPolicy(); void p;
  } catch (e) { toast(e.message, 'error'); }
};

/* ---------- 文件读取：自动探测编码（GBK/GB18030 或 UTF-8） ---------- */
async function readFileAutoEncoding(file) {
  const buf = await file.arrayBuffer();
  const bytes = new Uint8Array(buf);
  // UTF-8 BOM → utf-8
  if (bytes[0] === 0xEF && bytes[1] === 0xBB && bytes[2] === 0xBF) {
    return new TextDecoder('utf-8').decode(buf);
  }
  // 无 BOM：探测是否合法 UTF-8（非法 → 按中文 Windows 默认的 GB18030 解码）
  if (isValidUTF8(bytes)) return new TextDecoder('utf-8').decode(buf);
  try { return new TextDecoder('gb18030').decode(buf); }
  catch (e) { return new TextDecoder('utf-8').decode(buf); }
}
function isValidUTF8(b) {
  let i = 0, multi = 0;
  while (i < b.length) {
    const c = b[i];
    if (c < 0x80) { i++; continue; }
    if (c >= 0xC2 && c <= 0xDF) multi = 1;
    else if (c >= 0xE0 && c <= 0xEF) multi = 2;
    else if (c >= 0xF0 && c <= 0xF4) multi = 3;
    else return false;
    if (i + multi >= b.length) return false;
    for (let k = 1; k <= multi; k++) {
      if ((b[i + k] & 0xC0) !== 0x80) return false;
    }
    i += multi + 1;
  }
  void multi;
  return true;
}
function splitCSVLines(text) {
  return text.replace(/^\ufeff/, '').split(/\r?\n/);
}

/* ---------- CSV 下载（带鉴权头，blob 触发保存） ---------- */
async function downloadCSV(path) {
  try {
    const h = {};
    const k = localStorage.getItem(CRED_KEY);
    if (k) h['Authorization'] = 'Bearer ' + k;
    const r = await fetch('/api/' + path, { headers: h });
    if (r.status === 401) { openCred(); return; }
    if (!r.ok) throw new Error('HTTP ' + r.status);
    const blob = await r.blob();
    const cd = r.headers.get('Content-Disposition') || '';
    const m = cd.match(/filename="([^"]+)"/);
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = m ? m[1] : 'export.csv';
    a.click();
    URL.revokeObjectURL(a.href);
    toast('导出已开始');
  } catch (e) { toast('导出失败: ' + e.message, 'error'); }
}

/* ---------- 每页条数选择器 ---------- */
function bindPageSize(selId, st, rerender) {
  const el = $(selId);
  if (!el) return;
  if (!st.sizeInit) { el.value = String(st.limit); st.sizeInit = true; }
  el.onchange = () => {
    const v = +el.value;
    if (v > 0 && v !== st.limit) { st.limit = v; st.offset = 0; rerender(); }
  };
}
bindPageSize('dm-size', state.domains, renderDomains);
bindPageSize('rs-size', state.results, renderResults);
bindPageSize('hi-size', state.history, renderHistory);

/* ---------- 刷新与轮询 ---------- */
$('btn-refresh').onclick = () => render(state.view);
setInterval(() => { if (state.view === 'overview') renderOverview().catch(() => {}); }, 5000);

/* ---------- 启动 ---------- */
go(location.hash.slice(1) || 'overview');

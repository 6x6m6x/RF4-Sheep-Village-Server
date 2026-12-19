// 玩家：左边找人，右边看和改这个人的一切。
import {
  h, api, apiList, post, BASE, getToken, icon, toast, errText, pageHead, section, callout, badge, empty, btn, loading, Form, savebar, setLeaveGuard,
  tabs, searchBox, debounce, confirmDialog, dialog, fmt, timeText, relTime, navigate, segmented, hideSavebar, setPageCleanup, replaceHash,
} from '../core.js';
import { itemIcon } from '../widgets.js';

// 限时封禁：可设期限/理由、提前解封；未改时间时保留原始 Unix 秒（分钟控件精度）。
function toLocalInput(ts) {
  if (!ts) return '';
  const d = new Date(ts * 1000);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
}
function openBanDialog(p, reload) {
  const permanent = p.banned && !p.ban_until;
  const mode = h('select', { class: 'input' },
    h('option', { value: 'timed', text: '限时封禁', selected: !permanent }),
    h('option', { value: 'permanent', text: '永久封禁', selected: permanent }));
  const originalUntil = p.ban_until || 0;
  const originalLocal = toLocalInput(originalUntil);
  const until = h('input', { class: 'input', type: 'datetime-local', value: originalLocal });
  const dateField = h('label', { class: 'field', hidden: permanent }, '解封时间', until);
  mode.onchange = () => { dateField.hidden = mode.value === 'permanent'; };
  const reason = h('textarea', { class: 'textarea', rows: 6,
    style: { resize: 'vertical', width: '100%' } }, p.ban_reason || '');
  const count = h('small', { class: 'muted', style: { fontVariantNumeric: 'tabular-nums' } });
  const updateCount = () => {
    const length = [...reason.value].length;
    count.textContent = length + ' / 600';
    reason.setCustomValidity(length > 600 ? '理由最多 600 字' : '');
  };
  reason.oninput = updateCount;
  updateCount();
  dialog({
    title: p.banned ? `编辑封禁 · ${p.name}` : `封禁「${p.name}」`,
    desc: '封禁后玩家无法登录；期限与理由会在登录时展示给玩家。',
    body: h('div', { class: 'stack' },
      h('label', { class: 'field' }, '封禁方式', mode), dateField,
      h('label', { class: 'field' }, '封禁理由（玩家可见）', reason),
      h('div', { class: 'row', style: { justifyContent: 'space-between', gap: '1em' } },
        h('small', { class: 'muted', text: '理由最多 600 字；留空显示“未提供”。' }), count)),
    actions: [
      { label: '取消', kind: 'ghost' },
      { label: p.banned ? '保存' : '封禁', kind: 'danger solid', onClick: async () => {
        const timed = mode.value === 'timed';
        let end = 0;
        if (timed) end = until.value === originalLocal ? originalUntil : Math.floor(Date.parse(until.value) / 1000);
        if (timed && !(end > Date.now() / 1000)) {
          until.focus();
          throw new Error('解封时间必须晚于当前时间');
        }
        if (!reason.reportValidity()) throw new Error('理由最多 600 字');
        await post('/api/players/ban', { uid: p.uid, banned: true, ban_until: end, ban_reason: reason.value.trim() });
        toast(p.banned ? '封禁已更新' : '已封禁');
        reload();
      } },
    ],
  });
}

// ---------- 账号管理（原「用户管理」页并入玩家页，2026-12-19）----------
// 登录名即游戏昵称（大小写不敏感），建号后自动建档案，会立即出现在左侧玩家列表。
function openCreateAccountDialog(onCreated) {
  const uname = h('input', { class: 'input', placeholder: '登录用户名（即游戏昵称，中文可用）' });
  const pw = h('input', { class: 'input', type: 'password', placeholder: '密码（任意非空）' });
  const nick = h('input', { class: 'input', placeholder: '留空同用户名' });
  const note = h('input', { class: 'input', placeholder: '可选' });
  const body = h('div', { class: 'stack' },
    h('label', { class: 'field' }, h('span', { text: '用户名 / 登录昵称' }), uname),
    h('label', { class: 'field' }, h('span', { text: '密码' }), pw),
    h('label', { class: 'field' }, h('span', { text: '游戏内昵称' }), nick),
    h('label', { class: 'field' }, h('span', { text: '备注' }), note));
  dialog({
    title: '新建玩家账号',
    desc: '账号即登录用的游戏昵称；创建后自动建角色档案，会立即出现在左侧玩家列表。密码只要求非空，玩家也可在个人中心自行改密。',
    body,
    actions: [
      { label: '取消', kind: 'ghost' },
      { label: '创建', kind: 'primary', onClick: async () => {
        const name = uname.value.trim();
        if (!name || !pw.value) throw new Error('用户名与密码不能为空');
        const created = await post('/api/accounts', {
          username: name, password: pw.value,
          nickname: nick.value.trim(), note: note.value.trim(),
        });
        toast(`账号「${created.username}」已创建（UID ${created.userid}）`);
        onCreated?.();
      } },
    ],
  });
}

function openResetPasswordDialog(p, onDone) {
  const pw = h('input', { class: 'input', type: 'password', placeholder: '任意非空密码' });
  dialog({
    title: `重置登录密码 · ${p.name}`,
    desc: '新密码立即生效，旧密码随即失效；玩家也可在个人中心自行改密。',
    body: h('label', { class: 'field' }, h('span', { text: '新密码' }), pw),
    actions: [
      { label: '取消', kind: 'ghost' },
      { label: '确认改密', kind: 'danger', onClick: async () => {
        if (!pw.value) throw new Error('新密码不能为空');
        const uid = p.account?.userid || p.uid;
        await post('/api/accounts/update', { userid: uid, password: pw.value });
        toast('密码已更新');
        onDone?.();
      } },
    ],
  });
}

const TABS = [['profile', '概况'], ['items', '背包'], ['keepnet', '护鱼网'], ['records', '图鉴补录'], ['skills', '技能'], ['mail', '邮箱']];
const GRADE = ['未钓到', '钓到过', '达标', '星级', '蓝冠'];
const cents = (v) => (Number(v || 0) / 100).toFixed(2).replace(/\.00$/, '');
let QUERY = '';
// 玩家头像：列表里若有头像 URL 就显示小图，加载失败或未设置则回退到首字母。
function avatarEl(p) {
  const box = h('div', { class: 'avatar' });
  if (p.avatar) box.append(h('img', { src: p.avatar, alt: '', style: { width: '100%', height: '100%', borderRadius: '50%', objectFit: 'cover' }, onerror: () => { box.textContent = (p.name || '?').slice(0, 1); } }));
  else box.textContent = (p.name || '?').slice(0, 1);
  return box;
}

export default async function players(params) {
  const [uidParam, tabParam] = params;
  const listBox = h('div', { class: 'list' }, loading(4));
  const detail = h('div', {});
  const root = h('div', { class: 'page' },
    pageHead('玩家', '查看和修改角色的等级、货币、背包、护鱼网、图鉴和技能；新建账号、改密也在这里。',
      h('div', { class: 'row', style: { gap: '8px' } },
        btn('新建账号', () => openCreateAccountDialog(() => loadList()), 'primary sm', { icon: 'plus' }),
        btn('刷新', () => loadList(), 'sm', { icon: 'refresh' }))),
    h('div', { class: 'master-detail' },
      h('div', { class: 'card master' },
        h('div', { style: { padding: '12px' } }, searchBox('搜索昵称或 UID', debounce((v) => { QUERY = v; loadList(); }, 250), QUERY)),
        listBox),
      detail));
  let list = [];
  async function loadList() {
    try {
      list = await apiList('/api/players?q=' + encodeURIComponent(QUERY));
      listBox.replaceChildren(...(list.length ? list.map((p) => h('div', {
        class: 'list-item clickable' + (String(p.uid) === String(uidParam) ? ' on' : ''),
        onclick: () => navigate('players', p.uid),
      }, avatarEl(p),
      h('div', { class: 'grow' }, h('div', { class: 'title', text: p.name }), h('div', { class: 'sub', text: `UID ${p.uid} · ${p.level} 级` })),
      p.banned ? badge('已封禁', 'bad') : p.online ? badge('在线', 'ok', true) : null)) : [empty(QUERY ? '没有找到' : '还没有玩家', QUERY ? '换个关键词试试。' : '玩家第一次登录游戏后会出现在这里。')]));
      return list;
    } catch (e) { listBox.replaceChildren(empty('读取失败', errText(e))); return []; }
  }
  const loaded = await loadList();
  const timer = setInterval(() => { if (!document.hidden) loadList(); }, 8000);
  setPageCleanup(() => clearInterval(timer));
  if (!uidParam) {
    if (loaded.length) { setTimeout(() => navigate('players', loaded[0].uid), 0); }
    detail.replaceChildren(h('div', { class: 'card' }, empty('选择一个玩家', '在左边的列表里点一个玩家。')));
    return root;
  }
  detail.replaceChildren(h('div', { class: 'card card-pad' }, loading(5)));
  try {
    const p = await api('/api/players/detail?uid=' + encodeURIComponent(uidParam));
    detail.replaceChildren(playerDetail(p, TABS.some(([k]) => k === tabParam) ? tabParam : 'profile'));
  } catch (e) { detail.replaceChildren(h('div', { class: 'card' }, empty('读取玩家失败', errText(e)))); }
  return root;
}

function playerDetail(p, tab) {
  const reload = () => navigate('players', p.uid, current);
  let current = tab;
  let tabDirty = () => false;
  const pane = h('div');
  const show = async (t) => {
    if (t === current && pane.childNodes.length) return false;
    if (tabDirty()) {
      const ok = await confirmDialog({ title: '有修改还没保存', desc: '切换标签会放弃这些修改。', confirm: '放弃并切换' });
      if (!ok) return false;
    }
    current = t;
    tabDirty = () => false;
    replaceHash('#players/' + p.uid + '/' + t);
    hideSavebar(); setLeaveGuard(null);
    const builders = { profile, items, keepnet, records, skills, mail };
    pane.replaceChildren(builders[t](p, reload, (fn) => { tabDirty = fn; }));
  };
  const head = h('div', { class: 'row', style: { alignItems: 'flex-start', marginBottom: '6px' } },
    h('div', { class: 'avatar', style: { width: '44px', height: '44px', fontSize: '18px' }, text: (p.name || '?').slice(0, 1) }),
    h('div', { class: 'grow' },
      h('div', { class: 'row' }, h('h2', { style: { fontSize: '19px' }, text: p.name }), p.banned ? badge('已封禁', 'bad') : null),
      h('div', { class: 'muted small', text: `UID ${p.uid} · ${p.level} 级 · 经验 ${fmt(p.xp)}` })),
    h('div', { class: 'row' },
      btn('发邮件', () => navigate('mail', p.uid), 'sm', { icon: 'mail' }),
      btn('踢下线', async () => {
        if (!(await confirmDialog({ title: `把「${p.name}」踢下线？`, desc: '玩家会被断开连接，可以马上重新登录。', confirm: '踢下线' }))) return;
        try { await post('/api/players/kick', { uid: p.uid }); toast('已踢下线'); } catch (e) { toast(errText(e), 'bad'); }
      }, 'sm'),
      btn(p.banned ? '编辑封禁' : '封禁', () => openBanDialog(p, reload), p.banned ? 'sm' : 'danger sm', { icon: 'lock' }),
      p.banned ? btn('解除封禁', async () => {
        if (!(await confirmDialog({ title: `解除对「${p.name}」的封禁？`, desc: '解除后玩家可以正常登录。', confirm: '解除封禁' }))) return;
        try { await post('/api/players/ban', { uid: p.uid, banned: false }); toast('已解除封禁'); reload(); } catch (e) { toast(errText(e), 'bad'); }
      }, 'sm', { icon: 'check' }) : null));
  const banDetails = p.banned ? h('div', { class: 'muted small', style: { whiteSpace: 'pre-wrap', marginTop: '4px' } },
    `封禁：${p.ban_until ? '至 ' + timeText(p.ban_until) : '永久'} · 理由：${p.ban_reason || '—'}`) : null;
  if (banDetails) head.querySelector('.grow').append(banDetails);
  const counts = { items: p.item_count, keepnet: p.keepnet_count, mail: p.mail_count };
  const card = h('div', { class: 'card card-pad' }, head,
    tabs(TABS.map(([k, l]) => [k, l, counts[k]]), tab, show), pane);
  show(tab);
  return card;
}

// ---------- 概况 ----------
function profile(p, reload, setDirty) {
  const form = new Form();
  // 用户补丁（旧后台 UI 迁移）：头像 URL 字段 + 本地图片上传。
  const avatarField = form.field({ key: 'avatar', label: '头像', kind: 'string' }, p.avatar || '');
  avatarField.input = h('input', {
    type: 'text', class: 'input', value: avatarField.original, placeholder: 'https://... 或上传后自动填入',
    style: { flex: '1', minWidth: '180px' }, oninput: () => form.refresh(),
  });
  const avatarImg = h('img', {
    src: p.avatar || '', alt: '', style: { width: '44px', height: '44px', borderRadius: '8px', objectFit: 'cover', background: 'var(--surface-4)', display: p.avatar ? '' : 'none' },
    onerror: (e) => { e.target.style.display = 'none'; },
  });
  const avatarFile = h('input', {
    type: 'file', accept: 'image/png,image/jpeg,image/gif,image/webp', style: { display: 'none' },
    onchange: async (e) => {
      const f = e.target.files && e.target.files[0];
      if (!f) return;
      if (f.size > 8 * 1024 * 1024) { toast('图片不能超过 8MB', 'bad'); return; }
      const fd = new FormData(); fd.append('uid', String(p.uid)); fd.append('file', f);
      try {
        const r = await fetch(BASE + '/api/players/avatar', { method: 'POST', headers: { Authorization: 'Bearer ' + getToken() }, body: fd });
        const txt = await r.text(); let data = {};
        try { data = txt ? JSON.parse(txt) : {}; } catch (_) { data = {}; }
        if (!r.ok) throw new Error(data.error || ('HTTP ' + r.status));
        avatarField.input.value = data.avatar || '';
        avatarImg.src = data.avatar || ''; avatarImg.style.display = data.avatar ? '' : 'none';
        form.refresh(); toast('头像已上传并生效');
      } catch (err) { toast(errText(err), 'bad'); }
      e.target.value = '';
    },
  });
  const avatarRow = h('div', { class: 'row', style: { gap: '8px', alignItems: 'center', flexWrap: 'wrap' } },
    avatarImg, avatarField.input, avatarFile,
    btn('上传图片', () => avatarFile.click(), 'sm'));
  savebar(form, {
    onSave: async (v) => {
      const body = { uid: p.uid, name: form.value('name'), level: +form.value('level'), xp: +form.value('xp'),
        silver: Math.round(+form.value('silver') * 100), gold: Math.round(+form.value('gold') * 100), bank: Math.round(+form.value('bank') * 100) };
      // 用户补丁（旧后台 UI 迁移）：头像 URL 随档案一起保存。
      if (avatarField) body.avatar = avatarField.input.value.trim();
      if ('role' in v) body.role = +form.value('role');
      const m = +memberField.input.value;
      const exp = m === 1 && expInput.value ? Math.floor(new Date(expInput.value).getTime() / 1000) : 0;
      if ('membership' in v || 'membership_exp' in v) {
        if (m === 1 && (!exp || exp <= Date.now() / 1000)) throw new Error('限时会员需要选一个未来的到期时间');
        body.membership = m; body.membership_exp = exp;
      }
      await post('/api/players/update', body);
      toast('已保存。玩家在线时会立即看到变化。');
      setTimeout(reload, 400);
    },
  });
  setLeaveGuard(() => form.isDirty());
  setDirty(() => form.isDirty());
  // 会员：分段选择 + 到期时间
  const memberField = form.field({ key: 'membership', label: '会员', kind: 'string' }, String(p.membership || 0));
  memberField.input = h('input', { type: 'hidden', value: memberField.original });
  const toLocal = (ts) => { if (!ts) return ''; const d = new Date(ts * 1000); d.setMinutes(d.getMinutes() - d.getTimezoneOffset()); return d.toISOString().slice(0, 16); };
  const expField = form.field({ key: 'membership_exp', label: '到期', kind: 'string' }, toLocal(p.membership_exp));
  const expInput = h('input', { type: 'datetime-local', class: 'input', value: expField.original, style: { width: '240px' }, oninput: () => form.refresh() });
  expField.input = expInput;
  const expWrap = h('div', { class: 'row', hidden: String(p.membership) !== '1' }, h('span', { class: 'muted small', text: '到期时间' }), expInput);
  const seg = segmented([['0', '普通'], ['1', '限时会员'], ['2', '永久会员']], String(p.membership || 0), (v) => { memberField.input.value = v; expWrap.hidden = v !== '1'; form.refresh(); });
  const hh = p.happy_hour || {};
  const hhText = hh.enabled === false ? '欢乐时光已在「玩法规则」里关闭。' : !hh.qualified ? '普通玩家没有欢乐时光；会员当天首次抛竿/挖饵/制作后激活（经验+50%/鱼口+10%/熟练度+25%）。'
    : hh.started === false ? '欢乐时光就绪：当天首次抛竿/挖饵/制作后激活。'
    : `欢乐时光进行中，今日剩余约 ${Math.ceil((hh.remaining_seconds || 0) / 60)} 分钟。`;
  const hhReset = btn('重置', async () => {
    if (!(await confirmDialog({ title: `重置「${p.name}」的欢乐时光？`, desc: '恢复到今天首次登录、尚未激活的状态，今天的已用时长会清零。', confirm: '重置', danger: true }))) return;
    try { await post('/api/players/happy-hour/reset', { uid: p.uid }); toast('已重置，约 2 秒后生效'); setTimeout(reload, 2300); }
    catch (e) { toast(errText(e), 'bad'); }
  }, 'ghost sm');
  // 代发消息：以这个玩家的身份向全服公聊发一条消息。
  const sayText = h('textarea', { class: 'textarea', rows: 3, placeholder: '输入要代替他发送的消息', style: { width: '100%' } });
  const sayKind = h('select', { class: 'select' },
    h('option', { value: '0', text: '普通' }),
    h('option', { value: '1', text: 'ID带中括号' }),
    h('option', { value: '2', text: '管理员黄（末尾自动加　*****）' }));
  const saySection = section({
    title: '代发公聊消息',
    desc: '以该玩家身份向全体在线玩家发一条公聊，立即生效。',
    body: h('div', { class: 'stack' },
      h('div', { class: 'field' }, h('label', { text: '消息内容' }), sayText),
      h('div', { class: 'field' }, h('label', { text: '发言样式' }), sayKind),
      h('div', {}, btn('发送', async () => {
        const text = sayText.value.trim();
        if (!text) { toast('请输入消息内容', 'bad'); return; }
        if (!(await confirmDialog({ title: `代替「${p.name}」发公聊？`, desc: text, confirm: '发送' }))) return;
        try {
          await post('/api/players/say', { uid: p.uid, text, kind: +sayKind.value });
          toast('已发送，约 2 秒内送达'); sayText.value = '';
        } catch (e) { toast(errText(e), 'bad'); }
      }, 'primary sm', { icon: 'mail' }))),
  });
  // 成就与资格：管理员专用的一键完成。走管理指令队列，约 2 秒生效。
  const qualBranchNames = ['自动（最高等级）', '纺车竿', '汲钩(jigging)', '轻渔具', '手竿', '博洛尼亚/赛竿', '飞德竿', '鲤鱼', '海洋钓鱼'];
  const qualTitleSel = h('select', { class: 'select', style: { minWidth: '200px' } },
    ...qualBranchNames.map((nm, i) => h('option', { value: String(i), text: nm })));
  const progressSection = section({
    title: '成就与资格',
    desc: '管理员专用：一键点亮全部成就、完成全部资格任务；并指定该玩家对外展示的称号（昵称下方绿字「N级XX高手」）。仅改游戏进度与展示选择，不发物品；资格完成会自动补发对应奖杯。约 2 秒生效，玩家无需重登。',
    body: h('div', { class: 'stack' },
      h('div', { class: 'row', style: { gap: '10px', flexWrap: 'wrap' } },
        btn('一键完成所有成就', async () => {
          if (!(await confirmDialog({ title: `点亮「${p.name}」的全部成就？`, desc: '会把 achievement_def 里所有成就标记为已完成并点亮图标（约 130 项）。此操作会记入后台操作日志。', confirm: '一键完成' }))) return;
          try { await post('/api/players/achievements/complete', { uid: p.uid }); toast('已提交，约 2 秒后生效'); } catch (e) { toast(errText(e), 'bad'); }
        }, 'primary sm', { icon: 'check' }),
        btn('一键完成所有资格任务', async () => {
          if (!(await confirmDialog({ title: `完成「${p.name}」的全部资格任务？`, desc: '仅 8 个永久资格分支（纺车/手竿/飞德/鲤/海钓等）的每一条任务会补满进度并标记完成，不含新年与周年活动任务；同时自动补发对应分支奖杯。此操作会记入后台操作日志。', confirm: '一键完成' }))) return;
          try { await post('/api/players/qualifications/complete', { uid: p.uid }); toast('已提交，约 2 秒后生效'); } catch (e) { toast(errText(e), 'bad'); }
        }, 'primary sm', { icon: 'check' })),
      h('div', { class: 'row', style: { gap: '10px', alignItems: 'center', flexWrap: 'wrap' } },
        h('span', { class: 'muted small', text: '对外展示称号：' }), qualTitleSel,
        btn('设置称号', async () => {
          const branch = +qualTitleSel.value;
          const nm = qualBranchNames[branch];
          if (!(await confirmDialog({ title: `把「${p.name}」的展示称号设为「${nm}」？`, desc: branch === 0 ? '恢复自动：按该玩家已通过资格里等级最高的分支显示。' : '设为指定分支后，其他玩家打开其资料卡即可看到对应的绿字称号；玩家无需重登。此操作会记入后台操作日志。', confirm: '设置' }))) return;
          try { await post('/api/players/qual-title', { uid: p.uid, branch }); toast('已提交，约 2 秒后生效'); } catch (e) { toast(errText(e), 'bad'); }
        }, 'sm', { icon: 'check' }))),
  });
  // 按需发放奖赏面板奖杯：普通「发物品」不会出现在奖赏面板 3/16，必须走专用发放。
  const trophyChosen = new Set();
  const trophySearch = h('input', { class: 'input', placeholder: '搜索中文名 / 英文名 / 物品 ID，如 稀有鱼、鲤鱼、statuette_', style: { flex: '1', minWidth: '260px' } });
  const trophyList = h('div', { class: 'table-wrap', style: { maxHeight: '480px', overflow: 'auto', marginTop: '10px' } });
  const trophyCount = h('span', { class: 'muted small' });
  let trophyCache = [];
  function drawTrophies() {
    const q = trophySearch.value.trim().toLowerCase();
    const list = trophyCache.filter((t) => !q || [t.name_zh, t.name_en, t.name, t.item_id].filter(Boolean).join(' ').toLowerCase().includes(q));
    trophyCount.textContent = `已选 ${trophyChosen.size} / 显示 ${list.length} / 共 ${trophyCache.length} 种`;
    if (!list.length) { trophyList.replaceChildren(empty('没有匹配的奖杯', '试试中文名、英文名或 item_id；点「显示全部」清空搜索。')); return; }
    // 按 group 聚合，一个分组只出一次标题（后端已按 group+item_id 排序，这里再做一次兜底）。
    const groups = new Map();
    for (const t of list) {
      if (!groups.has(t.group)) groups.set(t.group, []);
      groups.get(t.group).push(t);
    }
    const rows = [];
    for (const [group, items] of groups) {
      rows.push(h('tr', {}, h('td', { colspan: 3, class: 'small muted', style: { paddingTop: '10px', fontWeight: '600' }, text: `${group}（${items.length}）` })));
      for (const t of items) {
        rows.push(h('tr', {},
          h('td', { style: { width: '36px' } }, h('input', { type: 'checkbox', checked: trophyChosen.has(t.item_id), style: { width: '16px', height: '16px', accentColor: 'var(--accent)', cursor: 'pointer' }, onchange: (e) => { e.target.checked ? trophyChosen.add(t.item_id) : trophyChosen.delete(t.item_id); trophyCount.textContent = `已选 ${trophyChosen.size} / 显示 ${list.length} / 共 ${trophyCache.length} 种`; } })),
          h('td', {}, h('div', { text: t.name || t.item_id }), t.name_zh ? h('div', { class: 'muted small', text: t.name_en || t.item_id }) : h('div', { class: 'muted small', text: '无中文名 · 可用 ID 搜索' })),
          h('td', { class: 'mono muted small', text: t.item_id })));
      }
    }
    trophyList.replaceChildren(h('table', { class: 'table' }, h('thead', {}, h('tr', {}, h('th', {}), h('th', { text: '奖杯（中文名优先）' }), h('th', { text: '物品 ID' }))), h('tbody', {}, rows)));
  }
  trophySearch.addEventListener('input', debounce(drawTrophies, 200));
  // ★该接口返回 {items:[...]} 对象，不是裸数组——必须用 api() 取 .items；
  // 用 apiList() 会把对象兜底成 []，表现为「搜不到任何结果」。
  api('/api/reward-trophies').then((r) => { trophyCache = (r && r.items) || []; drawTrophies(); }).catch((e) => trophyList.replaceChildren(empty('奖杯清单读取失败', errText(e))));
  const trophySection = section({
    title: '按需发放奖赏奖杯',
    desc: '奖赏面板（3/16）里的奖杯必须用专用通道发放才会显示——普通「发物品」只会进背包、面板看不到。默认展示全部奖杯，可按中文名、英文名或物品 ID 搜索；勾选后一键发放，已拥有的会自动跳过。详细用法见服务端 docs/reward-trophies.md。',
    actions: trophyCount,
    body: h('div', { class: 'stack' },
      h('div', { class: 'row', style: { gap: '8px' } }, trophySearch,
        btn('显示全部', () => { trophySearch.value = ''; drawTrophies(); }, 'sm'),
        btn('发放选中', async () => {
          const ids = [...trophyChosen];
          if (!ids.length) { toast('请先勾选要发放的奖杯', 'bad'); return; }
          if (!(await confirmDialog({ title: `给「${p.name}」发放 ${ids.length} 枚奖杯？`, desc: '已拥有的会自动跳过；发放后奖赏面板 3/16 立即显示。此操作会记入后台操作日志。', confirm: '发放' }))) return;
          try { await post('/api/players/reward-trophies', { uid: p.uid, item_ids: ids }); toast('已提交，约 2 秒后生效'); } catch (e) { toast(errText(e), 'bad'); }
        }, 'primary sm', { icon: 'plus' })),
      trophyList),
  });
  // 一键发放所有卡牌（卡牌 + 卡册）。
  const cardSection = section({
    title: '一键发放所有卡牌',
    desc: '把全部集换卡牌与卡册发到该玩家背包（已达到需求的自动跳过）。同一鱼种被多本卡册共用时会按最大需求数发足副本（最多 4 张），方便分别入册；卡牌会按鱼种自动填充卡面数据，发放后约 2 秒可在游戏里看到。',
    body: h('div', { class: 'row', style: { gap: '8px', flexWrap: 'wrap' } },
      btn('发放所有卡牌与卡册', async () => {
        if (!(await confirmDialog({ title: `给「${p.name}」发放所有卡牌？`, desc: '全部卡牌与卡册（约 280 种）逐个发放，共用鱼种按卡册需求补足副本，已满足的跳过；定义损坏的卡（无中文名/无价格）会自动跳过。此操作会记入后台操作日志。', confirm: '全部发放' }))) return;
        try { await post('/api/players/cards/grant-all', { uid: p.uid }); toast('已提交，约 2 秒后生效'); } catch (e) { toast(errText(e), 'bad'); }
      }, 'primary sm', { icon: 'plus' }),
      btn('清理损坏卡牌', async () => {
        if (!(await confirmDialog({ title: `清理「${p.name}」的损坏卡牌？`, desc: '删除定义损坏、卖不掉、显示俄文占位名的卡牌（如 card_c_bream/card_d_labrax 等 5 种）。正常卡牌不受影响。此操作会记入后台操作日志。', confirm: '清理' }))) return;
        try { await post('/api/players/cards/cleanup-invalid', { uid: p.uid }); toast('已提交，约 2 秒后生效'); } catch (e) { toast(errText(e), 'bad'); }
      }, 'sm', { icon: 'trash' })),
  });
  // 危险操作：彻底删除玩家（移植上游删除档案按钮的请求中状态，保留我方危险操作区块写法）。
  const delLabel = h('span', { text: '删除此玩家全部数据' });
  const delBusy = h('span', { text: '删除中…', hidden: true });
  const delBtn = h('button', { type: 'button', class: 'btn danger', onclick: async () => {
    if (!(await confirmDialog({ title: `彻底删除「${p.name}」？`, desc: '这会删除这个玩家的所有数据和档案，不可恢复！请确认已经备份。', confirm: '我确认，彻底删除', danger: true }))) return;
    delBtn.disabled = true;
    delBtn.classList.add('is-loading');
    delBtn.setAttribute('aria-busy', 'true');
    delLabel.hidden = true; delBusy.hidden = false;
    try {
      await post('/api/players/delete', { uid: p.uid });
      toast('删除成功');
      // 删除已生效，未保存的档案草稿也失去意义：清掉离开保护后直接回列表，不再弹确认。
      setLeaveGuard(null); hideSavebar();
      setTimeout(() => navigate('players'), 500);
    } catch (e) {
      delBtn.disabled = false;
      delBtn.classList.remove('is-loading');
      delBtn.removeAttribute('aria-busy');
      delLabel.hidden = false; delBusy.hidden = true;
      toast(errText(e), 'bad');
    }
  } }, icon('trash'), delLabel, delBusy);
  const dangerBlock = h('div', { style: { borderTop: '1px solid var(--line)', marginTop: '14px', paddingTop: '14px' } },
    h('h3', { class: 'small', style: { color: 'var(--bad)', margin: '0 0 6px' }, text: '危险操作' }),
    h('p', { class: 'muted small', style: { margin: '0 0 8px' }, text: '彻底删除这个玩家，包括背包、护鱼网、图鉴、邮件、技能、会员等全部数据和档案，且不可恢复。' }),
    delBtn);
  // 登录账号：登录名即昵称（改昵称会同步账号名）；改密按 uid 生效。
  const acc = p.account || null;
  const accountBlock = h('div', { style: { borderTop: '1px solid var(--line)', marginTop: '14px', paddingTop: '14px' } },
    h('h3', { class: 'small', style: { color: 'var(--muted)', margin: '0 0 8px' }, text: '登录账号' }),
    h('div', { class: 'row', style: { gap: '10px', flexWrap: 'wrap' } },
      h('span', { class: 'muted small', text: '登录名：' }),
      h('span', { text: (acc && acc.username) || p.name || '-' }),
      acc ? badge(acc.status === 'active' ? '账号正常' : '账号已停用', acc.status === 'active' ? 'ok' : 'bad') : null,
      btn('重置密码', () => openResetPasswordDialog(p, reload), 'sm', { icon: 'lock' })),
    h('p', { class: 'muted small', style: { margin: '6px 0 0' }, text: '玩家用昵称 + 密码登录游戏与个人中心；改昵称后登录名同步更新。新密码立即生效。' }));
  return h('div', { class: 'stack', style: { paddingTop: '4px' } },
    h('div', {},
      h('h3', { class: 'small', style: { color: 'var(--muted)', margin: '4px 0 4px' }, text: '角色' }),
      h('div', { class: 'field', style: { marginBottom: '6px' } }, h('label', { text: '头像（图片 URL 或本地上传）' }), avatarRow),
      form.row({ key: 'role', label: '发言样式', kind: 'int', min: 0, max: 2,
        help: '0=普通；1=ID带中括号；2=管理员同款黄色系统消息（ID显示*****，文本末尾自动附加*****）。其它值无效。' }, p.role || 0),
      form.row({ key: 'name', label: '昵称', kind: 'string', required: true }, p.name),
      form.row({ key: 'level', label: '等级', kind: 'int', min: 1, max: 58, unit: '级' }, p.level),
      form.row({ key: 'xp', label: '累计经验', kind: 'int', min: 0, help: '等级和经验要对得上，否则游戏里经验条会显示异常。' }, p.xp)),
    h('div', {},
      h('h3', { class: 'small', style: { color: 'var(--muted)', margin: '8px 0 4px' }, text: '货币' }),
      form.row({ key: 'silver', label: '银币', kind: 'float', min: 0, help: '按游戏里显示的数字填写，可以有两位小数。' }, cents(p.silver)),
      form.row({ key: 'gold', label: '金币', kind: 'float', min: 0 }, cents(p.gold)),
      form.row({ key: 'bank', label: '银行存款', kind: 'float', min: 0 }, cents(p.bank))),
    h('div', {},
      h('h3', { class: 'small', style: { color: 'var(--muted)', margin: '8px 0 10px' }, text: '会员' }),
      h('div', { class: 'stack' }, h('div', { class: 'row' }, seg, expWrap), h('div', { class: 'row', style: { gap: '8px' } }, h('span', { class: 'muted small', text: hhText }), hhReset))), saySection, progressSection, trophySection, cardSection, accountBlock, dangerBlock);
}

// ---------- 背包 ----------
// 改堆叠物品数量（PR744，我方中文直写 + 现有 dialog）。
function editItemQuantity(p, x, reload) {
  const input = h('input', {
    type: 'number', min: '1', max: '1000000000', step: '1', inputmode: 'numeric',
    value: String(x.qty),
  });
  const error = h('p', { class: 'hint', role: 'alert', hidden: true });
  let ref = null;
  let busy = false;
  const showError = (message) => {
    error.hidden = false;
    error.textContent = message;
    input.setAttribute('aria-invalid', 'true');
    input.focus();
    return true;
  };
  const submit = async () => {
    if (busy) return true;
    const qty = Number(input.value.trim());
    if (!Number.isSafeInteger(qty) || qty < 1 || qty > 1000000000) {
      return showError('数量必须是 1 到 1000000000 的整数');
    }
    busy = true;
    error.hidden = true;
    input.removeAttribute('aria-invalid');
    try {
      await post('/api/players/items/quantity', { uid: p.uid, guid: x.guid, qty });
      toast('数量已提交，约 2 秒后生效');
      ref?.close();
      setTimeout(reload, 2300);
    } catch (e) {
      showError(errText(e));
    } finally {
      busy = false;
    }
    return true;
  };
  input.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' || e.isComposing || e.keyCode === 229) return;
    e.preventDefault();
    submit();
  });
  ref = dialog({
    title: '修改物品数量',
    desc: `${p.name || p.uid} · ${x.name || x.item_id}`,
    body: h('div', {},
      error,
      h('label', { class: 'field' },
        h('span', { text: '新数量（仅可堆叠物品）' }), input)),
    actions: [
      { label: '取消', kind: 'ghost' },
      { label: '确定', kind: 'primary', onClick: () => submit() },
    ],
  });
}

function items(p, reload) {
  let q = '';
  const checked = new Set();
  const body = h('tbody');
  const selCount = h('span', { class: 'muted small' });
  const visible = () => (p.items || []).filter((x) => !q || `${x.item_id} ${x.name} ${x.guid}`.toLowerCase().includes(q));
  const delBtn = btn('删除选中物品', async () => {
    const guids = [...checked];
    if (!guids.length) { toast('先勾选要删除的物品', 'bad'); return; }
    if (!(await confirmDialog({ title: `删除选中的 ${guids.length} 件物品？`, desc: '这些物品会从背包或装备里删除，不能恢复。', confirm: `删除 ${guids.length} 件`, danger: true }))) return;
    try { await post('/api/players/items/delete', { uid: p.uid, guids }); checked.clear(); toast(`已删除 ${guids.length} 件，约 2 秒后生效`); setTimeout(reload, 2300); } catch (e) { toast(errText(e), 'bad'); }
  }, 'danger sm', { icon: 'trash', disabled: true });
  const allBox = h('input', { type: 'checkbox', style: { width: '16px', height: '16px', accentColor: 'var(--accent)', cursor: 'pointer' }, onchange: (e) => {
    for (const x of visible()) e.target.checked ? checked.add(x.guid) : checked.delete(x.guid);
    draw();
  } });
  const syncAll = () => {
    const rows = visible();
    allBox.checked = rows.length > 0 && rows.every((x) => checked.has(x.guid));
    allBox.indeterminate = rows.some((x) => checked.has(x.guid)) && !allBox.checked;
    delBtn.disabled = !checked.size;
    selCount.textContent = checked.size ? `已选 ${checked.size} 件` : '';
  };
  const draw = () => {
    const rows = visible();
    body.replaceChildren(...(rows.length ? rows.map((x) => h('tr', {},
      h('td', {}, h('input', { type: 'checkbox', checked: checked.has(x.guid), style: { width: '16px', height: '16px', accentColor: 'var(--accent)', cursor: 'pointer' }, onchange: (e) => { e.target.checked ? checked.add(x.guid) : checked.delete(x.guid); syncAll(); } })),
      h('td', {}, h('div', { class: 'row', style: { flexWrap: 'nowrap' } }, itemIcon(x.item_id), h('div', {}, h('b', { text: x.name || x.item_id }), h('span', { class: 'sub mono', text: x.item_id })))),
      h('td', { text: x.container === 'equip' ? '装备中' : x.container === 'bag' ? '背包' : (x.container || '') }),
      h('td', { class: 'num', text: fmt(x.qty) }),
      h('td', { class: 'num', text: x.durability === undefined || x.durability === null ? '—' : Number(x.durability) <= 1 ? (Number(x.durability) * 100).toFixed(1) + '%' : String(x.durability) }),
      h('td', {},
        (x.stackable === true && x.container !== 'rig' && !x.rig_guid
          ? btn('改量', () => editItemQuantity(p, x, reload), 'ghost sm') : null),
        btn('删除', async () => {
        if (!(await confirmDialog({ title: `删除「${x.name || x.item_id}」？`, desc: '从这个玩家的背包或装备里删除，不能恢复。', confirm: '删除', danger: true }))) return;
        try { await post('/api/players/items/delete', { uid: p.uid, guids: [x.guid] }); checked.delete(x.guid); toast('已删除，约 2 秒后生效'); setTimeout(reload, 2300); } catch (e) { toast(errText(e), 'bad'); }
      }, 'ghost sm')))) : [h('tr', {}, h('td', { colspan: 6 }, empty(q ? '没有匹配的物品' : '背包是空的')))]));
    syncAll();
  };
  draw();
  return h('div', { class: 'stack' },
    h('div', { class: 'row' }, h('div', { style: { flex: '1', minWidth: '200px' } }, searchBox('筛选物品名称或 ID', (v) => { q = v.toLowerCase(); draw(); })), delBtn, selCount),
    h('div', { class: 'table-wrap', style: { maxHeight: '62vh' } }, h('table', { class: 'table' },
      h('thead', {}, h('tr', {}, h('th', {}, allBox), h('th', { text: '物品' }), h('th', { text: '位置' }), h('th', { class: 'num', text: '数量' }), h('th', { class: 'num', text: '耐久' }), h('th', {}))), body)));
}

// ---------- 护鱼网 ----------
function keepnet(p, reload) {
  const rows = p.keepnet || [];
  return h('div', { class: 'stack' },
    h('div', { class: 'row' }, h('span', { class: 'grow muted small', text: `共 ${rows.length} 条鱼。删除后统计和鱼市会同步更新。` }), btn('放入一条鱼', () => addFish(p, reload), 'primary sm', { icon: 'plus' })),
    rows.length ? h('div', { class: 'table-wrap', style: { maxHeight: '62vh' } }, h('table', { class: 'table' },
      h('thead', {}, h('tr', {}, ['鱼', '重量', '档位', '地点', '饵', '时间', ''].map((t, i) => h('th', { class: i === 1 ? 'num' : '', text: t })))),
      h('tbody', {}, rows.map((x) => h('tr', {},
        h('td', {}, h('b', { text: x.name_zh || x.species }), h('span', { class: 'sub mono', text: x.species })),
        h('td', { class: 'num', text: fmt(x.weight_g) + ' g' }),
        h('td', {}, badge(GRADE[x.cat] || ('档位 ' + x.cat), x.cat >= 4 ? 'accent' : x.cat >= 3 ? 'warn' : '')),
        h('td', { text: x.keep_level || x.keep_loc || '—' }),
        h('td', { class: 'mono small', text: x.keep_bait || '—' }),
        h('td', { class: 'small muted', text: timeText(x.ts) }),
        h('td', {}, btn('删除', async () => {
          if (!(await confirmDialog({ title: '从护鱼网删除这条鱼？', desc: '不能恢复。', confirm: '删除', danger: true }))) return;
          try { await post('/api/players/keepnet/delete', { uid: p.uid, guids: [x.echo_guid] }); toast('已删除，约 2 秒后生效'); setTimeout(reload, 2300); } catch (e) { toast(errText(e), 'bad'); }
        }, 'ghost sm'))))))) : h('div', { class: 'card' }, empty('护鱼网是空的')));
}
function addFish(p, reload) {
  const form = new Form();
  const results = h('div', { class: 'card', style: { maxHeight: '200px', overflow: 'auto' } });
  const species = form.stacked({ key: 'species', label: '鱼种', kind: 'string', required: true, placeholder: '搜索鱼名，如 拟鲤', span: true }, '');
  const speciesInput = form.fields.get('species').input;
  const hint = h('div', { class: 'help' });
  speciesInput.addEventListener('input', debounce(async () => {
    const q = speciesInput.value.trim();
    if (!q) { results.replaceChildren(); return; }
    const list = await apiList('/api/fish/pool?limit=30&q=' + encodeURIComponent(q)).catch(() => []);
    results.replaceChildren(list.length ? h('div', { class: 'list' }, list.map((f) => h('div', { class: 'list-item clickable', onclick: () => { speciesInput.value = f.fish_key; hint.textContent = `${f.name_zh}，常见 ${fmt(f.min_g)}–${fmt(f.max_g)} g`; results.replaceChildren(); } },
      h('div', { class: 'grow' }, h('div', { class: 'title', text: f.name_zh }), h('div', { class: 'sub mono', text: f.fish_key })), h('span', { class: 'muted small', text: `${fmt(f.min_g)}–${fmt(f.max_g)} g` })))) : empty('没有找到', '换个鱼名或 ID 试试。'));
  }, 250));
  dialog({
    title: '放入护鱼网', size: 'lg',
    body: h('div', { class: 'stack' }, species, results, hint, h('div', { class: 'form-grid' },
      form.stacked({ key: 'weight_g', label: '重量（克）', kind: 'int', min: 1 }, '500'),
      form.stacked({ key: 'cat', label: '档位', kind: 'select', options: [['1', '普通'], ['2', '达标'], ['3', '奖杯'], ['4', '蓝冠']] }, '1'),
      form.stacked({ key: 'keep_level', label: '地点（可选）', kind: 'string', placeholder: '例如 level_001_lake' }, ''),
      form.stacked({ key: 'keep_loc', label: '场景（可选）', kind: 'string', placeholder: '例如 白河' }, ''),
      form.stacked({ key: 'keep_spot', label: '钓点编号（可选）', kind: 'int', min: 0 }, '0'),
      form.stacked({ key: 'keep_bait', label: '用的饵（可选）', kind: 'string', placeholder: '例如 worm_01' }, ''))),
    actions: [{ label: '取消', kind: 'ghost' }, {
      label: '放入', kind: 'primary', onClick: async () => {
        if (!form.validate(['species', 'weight_g'])) return true;
        await post('/api/players/keepnet/add', { uid: p.uid, species: form.value('species'), weight_g: +form.value('weight_g'), cat: +form.value('cat'), keep_level: form.value('keep_level'), keep_loc: form.value('keep_loc'), keep_spot: +form.value('keep_spot') || 0, keep_bait: form.value('keep_bait') });
        toast('已放入，约 2 秒后生效'); setTimeout(reload, 2300);
      },
    }],
  });
}

// ---------- 图鉴补录 ----------
function records(p, reload, setDirty) {
  const box = h('div', {}, loading(5));
  let data = null, level = '', q = '';
  const changes = new Map();
  setLeaveGuard(() => changes.size > 0);
  setDirty(() => changes.size > 0);
  const saveBtn = btn('保存补录', async () => {
    saveBtn.disabled = true;
    try {
      const r = await post('/api/players/records', { uid: p.uid, level, changes: [...changes.values()] });
      toast('已保存，并自动备份了存档（' + r.backup + '）');
      changes.clear(); await load(level);
    } catch (e) { toast(errText(e), 'bad'); saveBtn.disabled = false; }
  }, 'primary', { disabled: true });
  const sync = () => { saveBtn.disabled = !changes.size; saveBtn.textContent = changes.size ? `保存补录（${changes.size}）` : '保存补录'; };
  async function load(lv) {
    box.replaceChildren(loading(5));
    try { data = await api('/api/players/records?uid=' + p.uid + '&level=' + encodeURIComponent(lv || '')); level = data.level; draw(); }
    catch (e) { box.replaceChildren(empty('读取失败', errText(e))); }
  }
  function draw() {
    const mapSel = h('select', { class: 'select', style: { width: '220px' }, onchange: async (e) => {
      if (changes.size && !(await confirmDialog({ title: '这张地图的修改还没保存', desc: '切换地图会放弃这些修改。', confirm: '放弃并切换' }))) { e.target.value = level; return; }
      changes.clear(); sync(); load(e.target.value);
    } }, data.maps.map((m) => h('option', { value: m.level, text: m.name, selected: m.level === data.level })));
    const tbody = h('tbody');
    const rows = () => tbody.replaceChildren(...data.fish.filter((f) => !q || `${f.name} ${f.fish_key}`.toLowerCase().includes(q)).map((f) => {
      const c = changes.get(f.fish_key) || { fish_key: f.fish_key, grade: f.restored_grade || 0, weight_g: f.restored_weight_g || 0 };
      const sel = h('select', { class: 'select', style: { height: '30px' } }, [0, 1, 2, 3, 4].map((g) => h('option', { value: g, text: g === 0 ? '不补录' : GRADE[g], selected: +c.grade === g })));
      const w = h('input', { class: 'input num', style: { height: '30px', width: '130px' }, placeholder: '自动', value: c.weight_g || '' });
      const edit = () => { changes.set(f.fish_key, { fish_key: f.fish_key, grade: +sel.value, weight_g: +w.value || 0 }); sync(); };
      sel.addEventListener('change', () => { w.value = ''; edit(); });
      w.addEventListener('input', edit);
      return h('tr', {}, h('td', {}, h('b', { text: f.name }), h('span', { class: 'sub mono', text: f.fish_key })),
        h('td', {}, badge(GRADE[f.grade] || '未钓到', f.grade >= 4 ? 'accent' : f.grade >= 3 ? 'warn' : f.grade > 0 ? 'ok' : '')),
        h('td', { class: 'num', text: f.weight_g ? fmt(f.weight_g) + ' g' : '—' }), h('td', {}, sel), h('td', {}, w));
    }));
    rows();
    box.replaceChildren(h('div', { class: 'stack' },
      callout('info', '用于补齐图鉴。补录算一次钓获，但不给经验、货币，也不放进护鱼网。真实钓到的记录不会被覆盖。保存前会自动备份存档。建议在玩家下线时补录。'),
      h('div', { class: 'row' }, mapSel, h('div', { class: 'grow' }, searchBox('筛选鱼名', (v) => { q = v.toLowerCase(); rows(); })), saveBtn),
      h('div', { class: 'table-wrap', style: { maxHeight: '58vh' } }, h('table', { class: 'table' },
        h('thead', {}, h('tr', {}, h('th', { text: '鱼' }), h('th', { text: '现在' }), h('th', { class: 'num', text: '最重' }), h('th', { text: '补录为' }), h('th', { text: '补录重量（克）' }))), tbody))));
  }
  load('');
  return box;
}

// ---------- 技能 ----------
function skills(p, reload, setDirty) {
  const list = p.skills || [];
  const avail = Number(p.available_points ?? 0);
  const unsaved = new Set();
  setLeaveGuard(() => unsaved.size > 0);
  setDirty(() => unsaved.size > 0);
  const points = h('input', { class: 'input num', style: { width: '100px' }, value: avail, oninput: () => { unsaved.add('points'); } });
  return h('div', { class: 'stack' },
    h('div', { class: 'card', style: { padding: '14px 16px', background: 'var(--surface-2)' } }, h('div', { class: 'row' },
      h('div', { class: 'grow' }, h('b', { text: '未分配的技能点' }), h('div', { class: 'muted small', text: `等级累计获得 ${p.skill_total ?? 0} 点，已经用掉 ${p.skill_spent ?? 0} 点。` })),
      points, btn('保存', async () => {
        try { await post('/api/players/skills/points', { uid: p.uid, points: Math.max(0, Math.floor(+points.value || 0)) }); unsaved.delete('points'); toast('已保存'); } catch (e) { toast(errText(e), 'bad'); }
      }, 'primary sm'))),
    h('p', { class: 'muted small', text: '下面是每种钓法的熟练度（0–100%）。' }),
    h('div', { class: 'grid-2' }, list.map((s) => {
      const v = Number(s.points) || 0;
      const out = h('output', { text: v.toFixed(1) + '%' });
      const range = h('input', { type: 'range', min: 0, max: 100, step: 0.1, value: v, oninput: (e) => { out.textContent = Number(e.target.value).toFixed(1) + '%'; save.hidden = false; unsaved.add(s.skill_id); } });
      const save = btn('保存', async () => {
        try { await post('/api/players/skills/update', { uid: p.uid, skill_id: s.skill_id, points: +range.value }); unsaved.delete(s.skill_id); toast(`已保存「${s.name}」`); save.hidden = true; } catch (e) { toast(errText(e), 'bad'); }
      }, 'primary sm', { hidden: true });
      return h('div', { class: 'card', style: { padding: '12px 14px', background: 'var(--surface-2)' } },
        h('div', { class: 'row', style: { justifyContent: 'space-between' } }, h('b', { text: s.name }), save),
        h('div', { class: 'range-row', style: { marginTop: '6px' } }, range, out));
    })),
    h('div', {}, btn('全部清零', async () => {
      if (!(await confirmDialog({ title: '把所有熟练度清零？', desc: '所有钓法的熟练度都会变成 0%，不能恢复。', confirm: '清零', danger: true }))) return;
      try { for (const s of list) await post('/api/players/skills/update', { uid: p.uid, skill_id: s.skill_id, points: 0 }); unsaved.clear(); toast('已清零'); reload(); } catch (e) { toast(errText(e), 'bad'); }
    }, 'danger sm')));
}

// ---------- 邮箱 ----------
function mail(p, reload) {
  const rows = p.mails || [];
  return h('div', { class: 'stack' },
    h('div', { class: 'row' }, h('span', { class: 'grow muted small', text: '玩家自己删不掉领不出附件的坏邮件，可以在这里删掉后重新发。' }), btn('给他发邮件', () => navigate('mail', p.uid), 'primary sm', { icon: 'mail' })),
    rows.length ? h('div', { class: 'table-wrap', style: { maxHeight: '62vh' } }, h('table', { class: 'table' },
      h('thead', {}, h('tr', {}, h('th', { text: '内容' }), h('th', { text: '类型' }), h('th', { text: '状态' }), h('th', { text: '时间' }), h('th', {}))),
      h('tbody', {}, rows.map((m) => h('tr', {},
        h('td', { style: { whiteSpace: 'normal', maxWidth: '420px' }, text: m.text || '（只有附件）' }),
        h('td', { text: m.kind ? '带附件' : '文字' }),
        h('td', {}, m.read ? badge('已读') : badge('未读', 'accent')),
        h('td', { class: 'small muted', title: timeText(m.created_ts), text: relTime(m.created_ts) }),
        h('td', {}, btn('删除', async () => {
          if (!(await confirmDialog({ title: '删除这封邮件？', desc: '附件会一起丢弃，不能恢复。', confirm: '删除', danger: true }))) return;
          try { await post('/api/players/mail/delete', { uid: p.uid, ids: [m.id] }); toast('已删除'); setTimeout(reload, 300); } catch (e) { toast(errText(e), 'bad'); }
        }, 'ghost sm'))))))) : h('div', { class: 'card' }, empty('邮箱是空的')));
}

// 用户管理：玩家登录账号（gw_account），与个人中心注册共用同一张表。
import {
  h, api, apiList, post, icon, toast, errText, pageHead, section, callout,
  badge, empty, btn, loading, dialog, confirmDialog, searchBox,
  timeText, relTime, navigate,
} from '../core.js';

// ---------- 工具 ----------
const statusBadge = (s) => badge(s === 'active' ? '正常' : '已停用', s === 'active' ? 'ok' : 'bad');

function field(label, control) {
  return h('label', { class: 'field' }, h('span', { text: label }), control);
}

// ---------- 建号 ----------
function openCreateDialog(onCreated) {
  const uname = h('input', { class: 'input', placeholder: '登录用户名' });
  const pw = h('input', { class: 'input', type: 'password', placeholder: '密码（任意非空）' });
  const nick = h('input', { class: 'input', placeholder: '留空同用户名' });
  const note = h('input', { class: 'input', placeholder: '可选' });
  const body = h('div', { class: 'stack' },
    field('用户名', uname), field('密码', pw), field('游戏内昵称', nick), field('备注', note));
  dialog({
    title: '新建玩家账号',
    desc: '账号同时用于游戏登录与个人中心；注册后自动建角色档案。密码只要求非空。',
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

// ---------- 改密 ----------
function openPasswordDialog(a, onDone) {
  const pw = h('input', { class: 'input', type: 'password', placeholder: '任意非空密码' });
  dialog({
    title: `改密 · ${a.username}`,
    desc: '新密码立即生效，旧密码随即失效；玩家也可在个人中心自行改密。',
    body: field('新密码', pw),
    actions: [
      { label: '取消', kind: 'ghost' },
      { label: '确认改密', kind: 'danger', onClick: async () => {
        if (!pw.value) throw new Error('新密码不能为空');
        await post('/api/accounts/update', { userid: a.userid, password: pw.value });
        toast('密码已更新');
        onDone?.();
      } },
    ],
  });
}

// ---------- 审计日志 ----------
async function openLogs(a) {
  const rows = await apiList('/api/accounts/logs?userid=' + encodeURIComponent(a.userid));
  const body = rows.length
    ? h('div', { class: 'stack' }, ...rows.map((l) => h('div', { class: 'row', style: { gap: '10px' } },
        h('span', { class: 'muted small', text: timeText(l.ts) }),
        h('span', { text: l.action }),
        h('span', { class: 'muted small', text: (l.actor || '') + (l.detail ? ' · ' + l.detail : '') }))))
    : empty('暂无记录', '这个账号还没有操作日志。');
  dialog({ title: `操作记录 · ${a.username}`, body, actions: [{ label: '关闭' }] });
}

// ---------- 登录模式开关 ----------
async function modeSection(reload) {
  const state = await api('/api/tunables');
  const required = String(state.require_account_login || '0') !== '0';
  const box = h('div');
  const render = (on) => {
    box.replaceChildren(
      callout(on ? 'warn' : 'info', h('div', {},
        h('b', { text: on ? '当前：必须账号密码登录' : '当前：允许 IP 免密测试' }),
        h('div', { class: 'small muted', text: on
          ? '无凭据客户端一律拒绝；账号密码登录始终可用。'
          : '无账号客户端按来源 IP 进测试存档（仍受网关 accounts_fallback_ip 约束）。' }))),
      h('div', { class: 'row', style: { marginTop: '10px' } },
        btn(on ? '切换为允许 IP 免密' : '切换为必须账号登录', async () => {
          const next = !on;
          if (next && !(await confirmDialog({ title: '开启账号登录限制？', desc: '无凭据客户端将无法进游戏，请确认玩家都有正式账号。', confirm: '开启' }))) return;
          await post('/api/tunables', { key: 'require_account_login', value: next ? '1' : '0' });
          toast(next ? '已开启账号登录限制' : '已恢复 IP 免密测试');
          render(next);
          reload?.();
        }, on ? '' : 'danger')));
  };
  render(required);
  return section({ title: '登录模式', desc: '热生效，不用重启网关。', body: box });
}

// ---------- 主页面 ----------
export default async function accounts() {
  const head = pageHead('用户管理', '玩家登录账号：个人中心注册与后台建号共用。', [
    btn('新建账号', () => openCreateDialog(load), 'primary', { icon: 'plus' }),
  ]);
  const box = h('div', { class: 'stack' }, loading(4));
  const modeBox = h('div');
  const root = h('div', { class: 'stack' }, head, modeBox, box);

  let list = [];
  let query = '';
  async function load() {
    list = await apiList('/api/accounts');
    draw();
  }
  function draw() {
    const rows = list.filter((a) => !query || [a.username, a.note, a.profile_name, a.created_by, String(a.userid)]
      .filter(Boolean).join(' ').toLowerCase().includes(query.toLowerCase()));
    const search = searchBox('搜索账号 / 备注 / UID', (v) => { query = v; draw(); }, query);
    const tbody = h('tbody');
    for (const a of rows) {
      tbody.append(h('tr', {},
        h('td', { text: String(a.userid) }),
        h('td', {}, h('b', { text: a.username }), a.note ? h('div', { class: 'muted small', text: a.note }) : null),
        h('td', {}, a.has_profile
          ? h('button', { class: 'btn ghost sm', text: `${a.profile_name || a.username} · Lv.${a.profile_level || 1}`, onclick: () => navigate('players', a.userid, 'profile') })
          : badge('未建档案', 'warn')),
        h('td', {}, statusBadge(a.status)),
        h('td', { class: 'small muted', text: relTime(a.created_ts) }),
        h('td', {}, h('div', { class: 'row', style: { gap: '4px' } },
          btn('改密', () => openPasswordDialog(a, load), 'sm'),
          btn(a.status === 'active' ? '停用' : '启用', async () => {
            const next = a.status === 'active' ? 'disabled' : 'active';
            await post('/api/accounts/update', { userid: a.userid, status: next });
            toast(next === 'active' ? '账号已启用' : '账号已停用');
            load();
          }, 'sm'),
          btn('日志', () => openLogs(a), 'sm'),
          btn('删除', async () => {
            if (!(await confirmDialog({ title: `删除账号「${a.username}」？`, desc: '会同时清空该账号的角色档案（含背包、邮件），不可恢复。', confirm: '删除', danger: true }))) return;
            await post('/api/accounts/delete', { userid: a.userid });
            toast('账号与档案已删除');
            load();
          }, 'danger sm')))));
    }
    box.replaceChildren(section({
      title: '账号列表',
      desc: `共 ${rows.length} 个账号`,
      actions: search,
      body: rows.length
        ? h('table', { class: 'table' }, h('thead', {}, h('tr', {},
            h('th', { text: 'UID' }), h('th', { text: '账号' }), h('th', { text: '角色' }),
            h('th', { text: '状态' }), h('th', { text: '创建' }), h('th', { text: '操作' }))), tbody)
        : empty(query ? '没有匹配的账号' : '还没有账号', query ? '换个关键词试试。' : '点右上「新建账号」，或让玩家在个人中心自助注册。'),
    }));
  }

  modeBox.append(await modeSection(load));
  await load();
  return root;
}

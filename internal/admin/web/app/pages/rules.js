// 玩法规则：决定钓鱼「玩起来是什么感觉」。数值微调在「数值调整」页。
import { h, api, post, icon, toast, errText, pageHead, section, callout, badge, Form, savebar, setLeaveGuard, confirmDialog, render } from '../core.js';

const STYLES = [
  ['realistic', '真实鱼汛', '鱼按习性、天气、位置和饵料决定咬不咬。要研究钓点、选对饵，更接近真实钓鱼。', '下面八项规则中，除欢乐时光与探鱼器回声外全部开启'],
  ['legacy', '全随机', '任何鱼都可能咬任何饵，出鱼完全随机。轻松，适合随便玩玩。', '下面八项规则中，除欢乐时光与探鱼器回声外全部关闭'],
];
export const RULE_SWITCHES = [
  ['bite_gate_enabled', '饵要对口', '拟饵不会钓到不吃拟饵的鱼（如泥鳅、鲤科鱼）；钓层不对时几乎不咬。', '0'],
  ['fish_ecology_enabled', '鱼种习性', '252 种鱼各按习性决定咬不咬：水层、昼夜、季节、天气、水底环境、拟饵动作都有影响。', '0'],
  ['fish_weather_enabled', '天气与水温', '游戏里的气温和天气会影响鱼口；底钓、浮钓时鱼会断断续续地试口。', '0'],
  ['fish_distribution_enabled', '鱼群分布', '按区域调整鱼种权重，默认每 12 个现实小时重排；周期可在下方调整，昼夜活跃度另计。', '0'],
  ['marine_layer_enabled', '海钓水层影响', '开启后海钓钓组按海钓状态机修正水层：下沉按相对进度过渡，贴底为 0.93；关闭时回到旧的拟饵实时水层/固定贴底。', '0'],
  ['fish_bait_rules_enabled', '鱼会挑饵', '根据钩上挂的饵决定会来哪些鱼。每种鱼爱吃什么在「鱼饵偏好」里设置。', '0'],
  ['happy_hour_enabled', '欢乐时光', '会员当天首次抛竿、挖饵或制作后激活：有效时长内经验 +50%、鱼口 +10%、熟练度提升机会 +25%（默认 1 小时，可在「游戏参数」调整）。', '1'],
  ['sonar_echo', '探鱼器回声', '开启后船上探鱼器显示鱼群回声；关闭则只回空网格。默认开——空网格看起来像探鱼器坏了。只有客户端解不开回波包（会反复断线）时才需要关。', '1'],
];
const SPAWN = [
  ['grade_ratio', '按比例出鱼', '直接设定未达标、合格、奖杯、蓝冠四档鱼各占多少。最直观。'],
  ['fish_hunt', '鱼猎四阶段', '淡水按「日常 → 聚鱼 → 发窝 → 巨物」四个阶段逐步出好鱼，海钓和路亚同样适用。'],
  ['two_stage', '日常 / 打窝两档', '底钓、浮钓只有「日常」和「打窝后」两档，各自设定比例。海钓、路亚仍按四阶段。'],
];
const GRADES = [['below', '未达标', '#7f8b9a'], ['qualified', '合格', '#4cb3d4'], ['trophy', '奖杯', '#e0a743'], ['super', '蓝冠', '#9d7cf0']];
const GRADE_SETS = {
  grade_ratio: [{ prefix: 'grade_pct_', title: '四档比例', defs: [3, 87.5, 9, 0.5] }],
  two_stage: [
    { prefix: 'two_stage_daily_', title: '日常（没打窝）', defs: [10, 86.5, 3, 0.5] },
    { prefix: 'two_stage_baited_', title: '打窝后', defs: [1, 92, 6, 1] },
  ],
};
// 鱼会咬断线组：与「张力超过承力」的常规断线是两条独立通路，默认关（来自主分支）。
const BITE_OFF = [
  ['bite_off_enabled', '鱼会咬断线组', '狗鱼、哲罗鱼、雀鳝、鼠鲨这类掠食鱼能在搏鱼时咬断引线。关闭后只有常规的张力过载断线。', '0'],
  ['bite_off_over_pct', '鱼比引线重时的概率', '每次冲刺的咬断概率。官方口径 20%。', '20', 'float', '%', 0, 100],
  ['bite_off_under_pct', '鱼比引线轻时的概率', '鱼重没到引线承载时仍有小概率咬断。官方口径 4%。', '4', 'float', '%', 0, 100],
  ['bite_off_sprint_seconds', '冲刺判定间隔', '搏鱼期间两次咬断掷骰的最小间隔。官方「冲刺」是客户端本地机动，服务端用这个节拍近似。', '10', 'float', '秒', 1, 120],
];
const OTHER = [
  ['condition_health_enabled', '饥饿和寒冷会掉血', '关闭后生命值始终是满的，药品也不会消耗。', '1'],
  ['condition_fishing_pause_enabled', '钓鱼时精力不恢复', '竿在水里时精力暂停恢复，收竿后再恢复。关闭则一直正常恢复。', '1'],
  ['hook_nibble_enabled', '鱼会先嘬饵', '鱼咬钩前先轻嘬几下，抬竿太早会钓空。关闭后第一次抬竿不会判嘬饵。', '0'],
  ['float_f19_force_one', '浮钓自动上钩强度', '开启后浮钓族也按其他钓法的满强度上报（静置也会中鱼）；关闭则回到按鱼种、重量校准的曲线值，浮钓需要等黑漂。默认开。', '1'],
  ['bite_pace_enabled', '饵效控速', '开启后来鱼快慢由饵与动作共同决定：底钓/浮钓看饵对不对口；路亚/海钓铁板还看收线动作对不对口——饵与动作都对口时 1.5~6 秒内来鱼，动作不对口像差饵一样长时间才有鱼。只控节奏，不改出什么鱼。', '0'],
  ['workshop_instant_repair', '工坊秒修复', '打开后所有维修工单的工时为 0，玩家付款后立即完工；关闭则按正常工时等待。约 30 秒内生效。', '0'],
];

export default async function rules() {
  const [t, mode] = await Promise.all([api('/api/tunables'), api('/api/fish/bite_mode').catch(() => ({}))]);
  const val = (k, d) => (t[k] === undefined || t[k] === '' ? d : t[k]);
  const form = new Form();
  savebar(form, {
    onSave: async (values) => {
      for (const [key, value] of Object.entries(values)) await post('/api/tunables', { key, value: String(value) });
      toast('已保存，约 30 秒内生效');
      render();
    },
  });
  setLeaveGuard(() => form.isDirty());
  let saving = false; // 防止切换预设时重复提交（移植上游保护）

  // 玩法风格
  const cur = mode.mode || 'legacy';
  const styleCards = h('div', { class: 'grid-2' }, STYLES.map(([m, title, desc, note]) => {
    const on = cur === m;
    return h('button', {
      type: 'button', class: 'card', style: { textAlign: 'left', padding: '18px 20px', cursor: on ? 'default' : 'pointer', borderColor: on ? 'var(--accent)' : '', background: on ? 'var(--accent-soft)' : '' },
      onclick: async () => {
        if (on || saving) return;
        const ok = await confirmDialog({ title: `切换到「${title}」？`, desc: `${note}，${form.isDirty() ? '未保存的修改会被放弃。' : ''}约 30 秒内生效。`, confirm: '切换' });
        if (!ok) return;
        saving = true;
        try { await post('/api/fish/bite_mode', { mode: m }); toast(`已切换到「${title}」`); render(); } catch (e) { toast(errText(e), 'bad'); saving = false; }
      },
    }, h('div', { class: 'row', style: { justifyContent: 'space-between' } }, h('b', { style: { fontSize: '15px' }, text: title }), on ? badge('当前', 'accent') : null),
    h('p', { class: 'text-2 small', style: { marginTop: '6px' }, text: desc }));
  }));

  // 出鱼方式
  const spawnMode = val('grade_ratio_enabled', '1') === '1' ? 'grade_ratio' : val('two_stage_hunt_enabled', '0') === '1' ? 'two_stage' : val('fish_hunt_enabled', '0') === '1' ? 'fish_hunt' : '';
  const spawnCards = h('div', { class: 'grid-3' }, SPAWN.map(([m, title, desc]) => {
    const on = spawnMode === m;
    return h('button', {
      type: 'button', class: 'card', style: { textAlign: 'left', padding: '16px 18px', cursor: on ? 'default' : 'pointer', borderColor: on ? 'var(--accent)' : '', background: on ? 'var(--accent-soft)' : '' },
      onclick: async () => {
        if (on) return;
        if (form.isDirty() && !(await confirmDialog({ title: '有修改还没保存', desc: '切换出鱼方式会刷新页面，没保存的修改会丢失。', confirm: '继续切换' }))) return;
        try { await post('/api/fish/spawn_mode', { mode: m }); toast(`已切换到「${title}」，约 30 秒内生效`); render(); } catch (e) { toast(errText(e), 'bad'); }
      },
    }, h('div', { class: 'row', style: { justifyContent: 'space-between' } }, h('b', { text: title }), on ? badge('当前', 'accent') : null),
    h('p', { class: 'muted small', style: { marginTop: '6px' }, text: desc }));
  }));
  const gradeEditors = (GRADE_SETS[spawnMode] || []).map((set) => gradeEditor(form, set, t, spawnMode === 'grade_ratio'));

  return h('div', { class: 'page' },
    pageHead('玩法规则', '决定钓鱼玩起来是什么感觉。具体数字（咬钩快慢、经验倍率等）在「数值调整」里改。'),
    section({
      title: '玩法风格', desc: '一键切换下面八项规则的组合。',
      actions: cur === 'mixed' ? badge('自定义组合', 'warn') : null,
      body: h('div', { class: 'stack' }, styleCards, cur === 'mixed' ? callout('info', '下面的规则被单独改过，不属于任何一种预设。选择上面任一风格会整体覆盖。') : null),
    }),
    section({ title: '规则', desc: '每一项都可以单独开关，约 30 秒内生效。', body: h('div', {}, RULE_SWITCHES.map(([k, l, d, def]) => form.row({ key: k, label: l, help: d, kind: 'bool', def }, val(k, def)))) }),
    section({
      title: '出鱼方式', desc: '决定钓到的鱼里，好鱼（奖杯、蓝冠）占多少。三选一，点卡片切换。',
      body: h('div', { class: 'stack' }, spawnCards, ...gradeEditors,
        spawnMode === 'fish_hunt' ? callout('info', '鱼猎四阶段按玩家打窝、聚鱼的进度自动推进，没有需要手动设置的比例。') : null,
        !spawnMode ? callout('warn', '还没有选择出鱼方式，目前按旧版规则出鱼。') : null),
    }),
    section({ title: '其他', body: h('div', {},
      OTHER.map(([k, l, d, def]) => form.row({ key: k, label: l, help: d, kind: 'bool', def }, val(k, def))),
      form.row({ key: 'fish_distribution_period_real_hours', label: '鱼群重排周期（现实小时）', help: '鱼群散布与饵效抖动的共享重排周期，0.5~168 小时，默认 12；修改后约 30 秒内生效。', kind: 'float', min: 0.5, max: 168, def: '12' }, val('fish_distribution_period_real_hours', '12')),
      form.row({ key: 'hook_spawn_match_strength', label: '鱼钩大小影响出鱼', help: '0 表示不影响；1 表示大钩更容易钓到大鱼、小钩更容易钓到小鱼；2 更明显。选「按比例出鱼」时不起作用。', kind: 'float', min: 0, max: 2, def: '0' }, val('hook_spawn_match_strength', '0')),
      form.row({ key: 'hook_nibble_rate', label: '嘬饵概率', help: '抬竿时鱼只嘬饵没吞钩的概率，0~1。与钩号大小无关，钩型档案的咬口倍率仍会叠加。默认 0.04。', kind: 'float', min: 0, max: 1, def: '0.04' }, val('hook_nibble_rate', '0.04')),
      form.row({ key: 'star_resident_recatch_chance', label: '明星居民出现概率', help: '每次判鱼把基准鱼替换成在池明星居民（取过名的蓝冠公共鱼）的概率，0~1。设 0 关闭。默认 0.05。', kind: 'float', min: 0, max: 1, def: '0.05' }, val('star_resident_recatch_chance', '0.05')),
      form.row({ key: 'star_resident_growth_per_catch', label: '明星居民放生增长', help: '明星居民每次被放生时当前体重的增长比例（如 0.12 表示长 12%），体重越大增量越大；历史里保留当时体型不回写。默认 0.12。', kind: 'float', min: 0, max: 2, def: '0.12' }, val('star_resident_growth_per_catch', '0.12')),
      h('p', { class: 'muted small', style: { margin: '18px 0 6px', fontWeight: 600 }, text: '鱼会咬断线组（与常规张力断线互不影响，默认关）' }),
      BITE_OFF.map(([k, l, d, def, kind, unit, min, max]) =>
        form.row({ key: k, label: l, help: d, kind: kind || 'bool', def, unit, min, max }, val(k, def)))) }));
}

// 四档比例编辑：输入相对权重，实时显示换算后的百分比
function gradeEditor(form, set, t, interactive) {
  const bar = h('div', { style: { display: 'flex', height: '10px', borderRadius: '6px', overflow: 'hidden', background: 'var(--surface-4)' } });
  const legend = h('div', { class: 'row small', style: { gap: '16px' } });
  const fields = GRADES.map(([g, label], i) => {
    const key = set.prefix + g;
    return { key, label, f: form.field({ key, label, kind: 'float', min: 0, max: 100 }, t[key] ?? String(set.defs[i])) };
  });
  const track = h('div', { class: interactive ? 'grade-ratio-track' : null }, bar);
  const hint = h('span', { class: 'muted small' });
  const readWeights = () => fields.map(({ key }) => Math.max(0, Number(form.value(key)) || 0));
  const handles = interactive ? GRADES.slice(1).map((_, i) =>
    ratioHandle(i, fields, readWeights, track, () => form.refresh())) : [];
  track.append(...handles);
  const update = () => {
    const nums = readWeights();
    const sum = nums.reduce((a, b) => a + b, 0) || 1;
    const valid = !interactive || fields.every(({ key }) => {
      const raw = form.value(key), n = Number(raw);
      return raw !== '' && Number.isFinite(n) && n >= 0 && n <= 100;
    });
    let cumulative = 0;
    handles.forEach((handle, i) => {
      cumulative += nums[i] / sum * 100;
      track.style.setProperty('--boundary-' + i, cumulative + '%');
      const pair = nums[i] + nums[i + 1];
      const min = Math.max(0, pair - 100), max = Math.min(100, pair);
      handle.disabled = !valid || min >= max;
      handle.setAttribute('aria-valuemin', min);
      handle.setAttribute('aria-valuemax', max);
      handle.setAttribute('aria-valuenow', nums[i]);
      handle.setAttribute('aria-valuetext', GRADES[i][1] + ' ' + (nums[i] / sum * 100).toFixed(1) + '%');
    });
    hint.textContent = !interactive ? '填相对数量，会自动换算成百分比' :
      nums.every(n => n === 0) ? '总权重为 0，请先输入一档权重' : '可输入权重，也可拖动分界线调整';
    bar.replaceChildren(...nums.map((n, i) => h('div', { style: { width: (n / sum * 100) + '%', background: GRADES[i][2] } })));
    legend.replaceChildren(...nums.map((n, i) => h('span', {}, h('span', { style: { display: 'inline-block', width: '8px', height: '8px', borderRadius: '2px', background: GRADES[i][2], marginRight: '6px' } }),
      GRADES[i][1] + ' ', h('b', { text: (n / sum * 100).toFixed(1) + '%' }))));
  };
  const inputs = h('div', { class: 'grid-4' }, fields.map(({ label, f }) => {
    f.input = h('input', { class: 'input num', inputmode: 'decimal', value: f.original, oninput: () => { form.refresh(); if (!interactive) update(); } });
    f.errEl = h('div', { class: 'help', style: { color: '#f08a97' }, hidden: true });
    f.row = h('div', { class: 'field' }, h('label', { text: label }), f.input, f.errEl);
    return f.row;
  }));
  if (interactive) {
    // Form.reset() also calls refresh when the user discards a drag.
    const updateSavebar = form.onChange;
    form.onChange = () => { updateSavebar(form); update(); };
  }
  update();
  return h('div', { class: 'card', style: { padding: '16px 18px', background: 'var(--surface-2)' } },
    h('div', { class: 'row', style: { justifyContent: 'space-between', marginBottom: '10px' } }, h('b', { text: set.title }), hint),
    inputs, h('div', { style: { margin: interactive ? '22px 0 16px' : '14px 0 8px' } }, track), legend);
}

// Each gesture uses the starting weights so rounding never accumulates across moves.
function ratioHandle(i, fields, readWeights, track, refresh) {
  const label = GRADES[i][1] + ' / ' + GRADES[i + 1][1];
  const handle = h('button', { type: 'button', class: 'grade-ratio-handle', role: 'slider',
    'aria-label': label, title: label + '（拖动或按左右方向键调整）' });
  function transfer(weights, delta) {
    const left = weights[i], pair = left + weights[i + 1];
    const next = Math.max(0, pair - 100, Math.min(100, pair, left + delta));
    fields[i].f.input.value = Number(next.toPrecision(15));
    fields[i + 1].f.input.value = Number((pair - next).toPrecision(15));
    refresh();
  }
  let drag;
  handle.onpointerdown = e => {
    if (!e.isPrimary || e.button !== 0 || drag) return;
    drag = { id: e.pointerId, x: e.clientX, width: track.getBoundingClientRect().width, weights: readWeights() };
    handle.setPointerCapture(e.pointerId);
  };
  handle.onpointermove = e => {
    if (drag?.id !== e.pointerId || !drag.width) return;
    const total = drag.weights.reduce((a, b) => a + b, 0);
    const tenths = Math.round((e.clientX - drag.x) / drag.width * 1000);
    transfer(drag.weights, total * tenths / 1000);
  };
  handle.onlostpointercapture = () => { drag = null; };
  handle.onkeydown = e => {
    const weights = readWeights();
    const step = weights.reduce((a, b) => a + b, 0) / 100;
    const deltas = { ArrowLeft: -step, ArrowDown: -step, ArrowRight: step, ArrowUp: step,
      Home: -weights[i], End: weights[i + 1] };
    if (!Object.hasOwn(deltas, e.key)) return;
    e.preventDefault();
    transfer(weights, deltas[e.key]);
  };
  return handle;
}

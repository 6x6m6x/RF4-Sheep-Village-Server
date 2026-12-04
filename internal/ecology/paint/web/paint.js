// 鱼群画笔编辑器：以鱼为中心，在纸地图上涂 8m 细格设置出鱼分布。
// 每条鱼三种模式：global 全域 / deep 深水 / area 区域涂色。
// 只有基础权重/格权重固定上限 199（2026-12-02 拍板），输入框直接填数、不再用滑条。
// 热点倍率无固定上限，但已有热点区时动态封顶：非热点格折算后不得低于 1
// （2026-12-03 拍板）；热点权重 = 基础权重 × 生效倍率，只读展示。
// 坐标换算与 zones.js 同源：图像像素 = (世界-原点)*scale+offset，Z 轴翻转。
import { h, api, post, toast, errText, btn, svg, callout, badge, segmented, tabs, dialog, webURL } from '../app/core.js';

// 离开守卫/页面清理的注册方式在两版 core 不同：
//   - 官方 v0.1.12：由 render() 的 scope 提供 scope.setLeaveGuard / scope.setPageCleanup（不是顶层导出）；
//   - 1.11 分支：core.js 顶层导出 setLeaveGuard / setPageCleanup。
// 静态 import 顶层名字会在 v0.1.12 触发 "does not provide an export named" 使整个模块加载失败，
// 所以这里改为动态解析：优先用调用方传入的 scope，缺省时再动态探测顶层导出（兼容 1.11）。
let _coreHooks = null;
async function coreHooks(scope) {
  if (scope && (scope.setLeaveGuard || scope.setPageCleanup)) {
    return {
      setLeaveGuard: scope.setLeaveGuard || (() => {}),
      setPageCleanup: scope.setPageCleanup || (() => {}),
    };
  }
  if (!_coreHooks) {
    const core = await import('../app/core.js');
    _coreHooks = {
      setLeaveGuard: core.setLeaveGuard || (() => {}),
      setPageCleanup: core.setPageCleanup || (() => {}),
    };
  }
  return _coreHooks;
}

const CELL = 8;             // 8 米细格
// 格坐标绝对护栏（±8192 格 = ±65536 米），与后端 store.FishCellAbsMax 一致。
// 纸地图原点可为负（如 Kirzah River -500,-500），大图跨度可达 3000 米，
// 所以不能用 fish_active_zone_span（0..127）当地图边界来过滤涂色格。
const CELL_ABS_MAX = 8192;
const SIZE = 2048;
const PALETTE = ['#ff6b6b', '#ff9f43', '#ffd93d', '#6bcB77', '#4d96ff', '#9b59b6', '#00d2d3', '#f368e0', '#a3e635', '#fd7e14', '#20c997', '#e83e8c'];
const PALETTE_LABEL = ['红', '橙', '黄', '绿', '蓝', '紫', '青', '粉', '青柠', '橘', '薄荷', '玫红'];
const MODE_NAME = { global: '全域', deep: '深水', area: '区域' };
// 水域标记：固定四种颜色；alpha 通道 = 水深（0~255，1 单位 = 1 米）。
const WATER = [
  { key: 'river', label: '流动河水', color: '#34c759' },
  { key: 'sea', label: '海水', color: '#3f7bff' },
  { key: 'pond', label: '单独池塘', color: '#9b6b3f' },
  { key: 'dead', label: '断头河', color: '#e3c53f' },
  { key: 'erase', label: '擦除水域', color: '#888888' },
];
const WATER_COLOR = Object.fromEntries(WATER.map((w) => [w.key, w.color]));
// 鱼群与水域共用同一套画笔大小；0 = 单格，适合描窄河沟或逐格微调。
const RADII = [0, 4, 8, 16, 24, 40, 80, 160];
// 模块级：切换「鱼群画笔 / 水域画笔」页时保留上次选中的画笔大小。
let LAST_RADIUS = 8;
const SVG = {
  brush: '<path d="M18.4 2.6a2 2 0 0 1 3 3L12 15l-4-4Z"/><path d="M7 14c-2 0-3.5 1.5-3.5 3.5 0 1.4-.5 2.5-1.5 3 3 .5 7-1 7-4.5"/>',
  erase: '<path d="M3 15l6-6 6 6-3 3H6zM9 9l6-6 6 6-6 6"/>',
  pan: '<path d="M18 11V6a2 2 0 0 0-4 0v5M14 10V4a2 2 0 0 0-4 0v6M10 10.5V6a2 2 0 0 0-4 0v8"/>',
  hotspot: '<path d="M12 2s6 7 6 11a6 6 0 0 1-12 0c0-4 6-11 6-11z"/><path d="M12 8v8M8 12h8"/>',
  pin: '<path d="M12 21s7-6.2 7-12a7 7 0 1 0-14 0c0 5.8 7 12 7 12z"/><circle cx="12" cy="9" r="2.5"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  minus: '<path d="M5 12h14"/>',
  fit: '<path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"/>',
  trash: '<path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14"/>',
  eye: '<path d="M1 12s4-7 11-7 11 7 11 7-4 7-11 7S1 12 1 12z"/><circle cx="12" cy="12" r="3"/>',
  inspect: '<circle cx="10.5" cy="10.5" r="6.5"/><path d="M15.5 15.5 21 21M10.5 7.5v6M7.5 10.5h6"/>',
  // 查询/点击工具（工具名 select）：toolBtn('select') 用 SVG['select'] 取图标，键名必须与工具名一致，
  // 否则 svg(undefined) 画出空按钮（此前键名叫 cursor，导致第一个按钮只剩纯色方块）。
  // 实心箭头：svg() 统一 fill=none，这里显式 fill，保证小尺寸下清晰可见。
  select: '<path d="M4.5 2.5 4.5 19.5 9.1 15.1 12.4 21.6 15.4 20.2 12.1 13.9 18.5 13.9Z" fill="currentColor" stroke="currentColor" stroke-width="1.6"/>',
  cursor: '<path d="M4.5 2.5 4.5 19.5 9.1 15.1 12.4 21.6 15.4 20.2 12.1 13.9 18.5 13.9Z" fill="currentColor" stroke="currentColor" stroke-width="1.6"/>',
  close: '<path d="M6 6l12 12M18 6 6 18"/>',
  water: '<path d="M12 2s6 7 6 11a6 6 0 0 1-12 0c0-4 6-11 6-11z"/>',
  // 活动区＝一条描边的鱼；热点区＝两条重叠的描边的鱼。与工具栏其它图标同尺寸。
  fishSingle: '<path d="M6.6 12c1.2-3.3 4.3-5.5 7.5-5.5 3.4 0 5.9 2.4 6.9 5.5-1 3.1-3.5 5.5-6.9 5.5-3.2 0-6.3-2.2-7.5-5.5Z"/><path d="M17.4 10.9v.02"/><path d="M6.6 12 3 9v6l3.6-3Z"/>',
  fishDouble: '<g transform="translate(-2.2,2.2)"><path d="M6.6 12c1.2-3.3 4.3-5.5 7.5-5.5 3.4 0 5.9 2.4 6.9 5.5-1 3.1-3.5 5.5-6.9 5.5-3.2 0-6.3-2.2-7.5-5.5Z"/><path d="M6.6 12 3 9v6l3.6-3Z"/></g><g transform="translate(2,-2.2)"><path d="M6.6 12c1.2-3.3 4.3-5.5 7.5-5.5 3.4 0 5.9 2.4 6.9 5.5-1 3.1-3.5 5.5-6.9 5.5-3.2 0-6.3-2.2-7.5-5.5Z"/><path d="M6.6 12 3 9v6l3.6-3Z"/></g>',
  bait: '<path d="M12 3c3 4 5.5 7.4 5.5 10a5.5 5.5 0 0 1-11 0C6.5 10.4 9 7 12 3Z"/><path d="M10 14.3c.6.9 1.7 1.3 2.7 1.1"/>',
};

// 稳定配色：鱼 key 哈希到调色板，保证每种鱼颜色始终一致
function autoColor(key) {
  let hash = 0;
  for (let i = 0; i < key.length; i++) hash = (hash * 31 + key.charCodeAt(i)) >>> 0;
  return PALETTE[hash % PALETTE.length];
}
const hexToRgb = (hex) => { const n = parseInt((hex || '#888').slice(1), 16); return [(n >> 16) & 255, (n >> 8) & 255, n & 255]; };
// 基础权重上限固定 199（画笔页输入框口径）；热点倍率按冷格≥1动态封顶，预设只决定新配置初值。
const W_MAX = 199;
const clampW = (w) => Math.max(1, Math.min(W_MAX, Math.round(Number(w) || 1)));
// fish_active_boost.source 的默认导入前缀；无热点区时对默认分档显示倍率 1，
// 后台手改过（source 不是默认前缀）的值照常显示、照常参与热点权重计算。
const AUTO_BOOST_SOURCE = 'fish_config_all';
// alpha 从 21 起，到上限时 150；不同地图上限不同但视觉刻度一致。
const alphaOf = (w) => Math.round(21 + (clampW(w) - 1) / Math.max(1, W_MAX - 1) * 129);
const r2n = (v) => Math.round((Number(v) || 0) * 100) / 100;
// 与后端 baitfirst.ClusterMaxBoost 同一口径：保证冷格折算后权重 >=1 的最大倍率。
// needCold 先向上取两位，倍率再向下取两位，避免浮点误差把冷格压到 1 以下。
function hotspotCap(total, hotSum, minCold) {
  if (!(total > 0) || !(hotSum > 0) || !(hotSum < total) || !(minCold > 0)) return Infinity;
  const needCold = Math.ceil((1 / minCold) * 100) / 100;
  const cap = Math.floor(((total - needCold * (total - hotSum)) / hotSum) * 100 + 1e-6) / 100;
  return Math.max(1, cap);
}

export async function paintEditor({ area, roster, mode = 'fish', view, scope }) {
  const { setLeaveGuard, setPageCleanup } = await coreHooks(scope);
  const loc = area.loc;
  // 生态编辑器：活动区 / 热点区 / 水域 三种工作视图。
  // 旧入口 mode='water' 仍落到水域；paint/fish 落到活动区。view 可显式指定。
  const initialView = view === 'water' || view === 'hotspot' || view === 'activity'
    ? view : (mode === 'water' ? 'water' : 'activity');
  const kind = area.map_kind || 'none';
  const cal = area.calibration && area.calibration.paper ? area.calibration : null;
  const canDraw = kind === 'grid' && !!cal && !!area.texture;
  const P = cal ? cal.paper : null;
  const fishName = new Map((roster || []).map((f) => [f.fish_key, f.name_zh || f.fish_key]));
  // 预设初值表由后台的修复权重表下发（reload 时填入），不再取 roster 的 base_weight。
  const fishPresetW = new Map();

  // cfg: fish_key -> { mode, weight, color, deep_min_m, cells: Map<"gx,gz",weight>,
  //                    zoneCells: Set<"gx,gz">, points: Set<"gx,gz"> }
  // 生态化口径：热点区（原活跃区）唯一来源是手涂格 zoneCells，不再有自动方块、
  // 3 天重掷、随机/固定/混合模式；固定点位退化为每条鱼自身的视觉证据标记。
  const S = {
    cfg: new Map(), sel: new Set(), active: null, dirty: false,
    // 每条鱼的热点倍率真源（fish_active_boost），用于涂热点/改倍率时即时算下限。
    boosts: {}, lastFloorToast: -Infinity,
    showZones: true,
    // ecoView: 'activity' 活动区 / 'hotspot' 热点区 / 'water' 水域；顶部工具栏切换。
    // brushScope 仍表示鱼群画笔当前作用对象，活动区视图=activity、热点区视图=hotspot。
    ecoView: initialView,
    brushScope: initialView === 'hotspot' ? 'hotspot' : 'activity',
    water: new Map(), waterKind: 'river', waterDepth: 20, waterDirty: false, waterVisible: false,
    mode: initialView === 'water' ? 'water' : 'fish', tool: 'select', radius: LAST_RADIUS, erase: false,
    view: { tx: 0, ty: 0, k: 1 }, fitted: false, imgOk: false,
    stroke: null, filter: '', pointListOpen: false, hoverPoint: null,
    // 右侧栏页签：鱼种 / 鱼饵。鱼饵页筛选后可拖到地图或点选后点格子查询。
    rightTab: 'fish',
    baitPage: { cat: 0, sub: 0, q: '', items: [], categories: [], loading: false, selected: null },
    // 鱼情浮框：view=cell 点位全部鱼 / bait 该饵的鱼 / fish 该鱼的适口饵排名。
    inspect: { open: false, gx: 0, gz: 0, view: 'cell', bait: '', baitName: '', fishKey: '', fishName: '',
      cat: 0, sub: 0, rows: [], loading: false, hour: 0, zoneOn: false, denomFloor: 0, denom: 0,
      presentWeight: 0, totalWeight: 0, pointWeight: 0, total: 0, active: false,
      expect: null, expectSeq: 0,
      pos: null, drag: null },
  };
  setLeaveGuard(() => S.dirty || S.waterDirty);

  // 参数联动：编辑器里任何改动都自动写库并让落饵详情重算，
  // 「保存」降级为离开页面时的最终兜底。用 debounce 聚合连续涂色，
  // 避免每次 pointermove 都触发一次写库。
  let autoSaveTimer = null;
  let autoSaving = false;
  let autoSaveAgain = false;
  const AUTO_SAVE_MS = 700;
  // 涂热点格后重画属性栏：无热点区时倍率显示 1，一旦有热点格要立刻回读
  // fish_active_boost 的真实分档（普通鱼 12），避免界面还停在 1 造成误解。
  let boostRefreshTimer = null;
  function scheduleBoostRefresh() {
    if (boostRefreshTimer) clearTimeout(boostRefreshTimer);
    boostRefreshTimer = setTimeout(() => { boostRefreshTimer = null; refreshProps(); }, 200);
  }
  // 若落饵详情视图正开着，任何写库/参数变化后都重算当前格权重。
  function refreshInspectIfOpen() {
    const ins = S.inspect;
    if (!ins.open) return;
    if (ins.view === 'bait' && !ins.bait) return;
    if (ins.view === 'fish' && !ins.fishKey) return;
    fetchInspectWeights();
  }
  function markDirty() {
    S.changeSeq = (S.changeSeq || 0) + 1;
    S.dirty = true;
    if (autoSaveTimer) clearTimeout(autoSaveTimer);
    autoSaveTimer = setTimeout(() => { autoSaveTimer = null; flushAutoSave(); }, AUTO_SAVE_MS);
  }
  const splitCK = (ck) => ck.split(',').map(Number);
  function cfgBody(key, cfg) {
    const cells = [...cfg.cells.entries()].map(([ck, w]) => { const [gx, gz] = splitCK(ck); return [gx, gz, w]; });
    const zone_points = [...cfg.points].map(splitCK);
    const zone_cells = [...cfg.zoneCells].map(splitCK);
    return { loc, fish_key: key, mode: cfg.mode, weight: cfg.weight, color: cfg.color, deep_min_m: cfg.deep_min_m,
      enabled: true, cells, group: cfg.group || '', zone_enabled: cfg.zoneEnabled !== false,
      zone_mode: cfg.zoneMode || 'random', zone_points, zone_cells };
  }
  async function flushAutoSave() {
    if (autoSaving) { autoSaveAgain = true; return; }
    const saveSeq = S.changeSeq || 0;
    const toSave = [], toDelete = [];
    for (const [key, cfg] of S.cfg) {
      if (!cfg.touched) continue;
      if (cfg.mode === 'area' && !cfg.cells.size) {
        if (cfg.group) { cfg.mode = 'global'; toSave.push([key, cfg]); }
        else if (cfg.persisted) toDelete.push(key);
        else S.cfg.delete(key);
        continue;
      }
      toSave.push([key, cfg]);
    }
    if (!toSave.length && !toDelete.length) { S.dirty = false; return; }
    autoSaving = true;
    try {
      for (const [key, cfg] of toSave) {
        await post('/api/fish/paint', cfgBody(key, cfg));
        cfg.persisted = true;
      }
      for (const key of toDelete) {
        await post('/api/fish/paint/delete', { loc, fish_key: key });
        S.cfg.delete(key);
      }
      // 热点区恒按手涂格生效，配置写库即生效：落饵详情按新权重重算。
      S.dirty = saveSeq !== (S.changeSeq || 0);
      drawActive(); updateSideStats();
      refreshInspectIfOpen();
    } catch (e) {
      // 自动保存失败保留脏标记，交给「保存」兜底，不静默吞错。
      S.dirty = true;
      toast('自动保存失败，可点「保存」重试：' + errText(e), 'bad');
    } finally {
      autoSaving = false;
      if (autoSaveAgain) { autoSaveAgain = false; markDirty(); }
    }
  }

  const toImg = (wx, wz) => [(wx - cal.origin_x) * P.scale + P.offset_x, P.height - ((wz - cal.origin_z) * P.scale + P.offset_z)];
  const toWorld = (px, pz) => [cal.origin_x + (px - P.offset_x) / P.scale, cal.origin_z + ((P.height - pz) - P.offset_z) / P.scale];
  const hud = (wx, wz) => [(wx - (cal.display_origin_x ?? cal.origin_x)) / 5, (wz - (cal.display_origin_z ?? cal.origin_z)) / 5];
  const r0 = (v) => String(Math.round(v));
  const cellKey = (gx, gz) => gx + ',' + gz;
  // spot_fish 记的是 HUD 显示坐标（1 显示单位 = 5 世界单位），反算后落到 8m 细格。
  function hotspotCells(spot, catches) {
    const p = String(spot || '').split(':');
    if (p.length < 2) return []; // 海图区号（单个数字）不参与内陆画笔
    const hx = Number(p[0]), hz = Number(p[1]);
    if (!Number.isFinite(hx) || !Number.isFinite(hz)) return [];
    const ox = cal.display_origin_x ?? cal.origin_x, oz = cal.display_origin_z ?? cal.origin_z;
    const gx = Math.floor((hx * 5 + ox) / CELL), gz = Math.floor((hz * 5 + oz) / CELL);
    const rad = catches >= 8 ? 1 : 0;
    const out = [];
    for (let dx = -rad; dx <= rad; dx++) for (let dz = -rad; dz <= rad; dz++) {
      const x = gx + dx, z = gz + dz;
      if (Math.abs(x) > CELL_ABS_MAX || Math.abs(z) > CELL_ABS_MAX) continue;
      out.push(cellKey(x, z));
    }
    return out;
  }

  // ---------- DOM ----------
  const cvGrid = h('canvas', { width: SIZE, height: SIZE });
  const cvWater = h('canvas', { width: SIZE, height: SIZE });
  const cvPaint = h('canvas', { width: SIZE, height: SIZE });
  const cvActive = h('canvas', { width: SIZE, height: SIZE });
  const cvTop = h('canvas', { width: SIZE, height: SIZE });
  const img = h('img', { alt: '', draggable: 'false' });
  const inner = h('div', { class: 'zmap-inner' }, img, cvWater, cvGrid, cvPaint, cvActive, cvTop);
  const stage = h('div', { class: 'zmap-stage' }, inner);
  const readout = h('span', { class: 'grow' });
  // 顶部工具栏切换生态视图：活动区 / 热点区 / 水域；isWater 随之动态变化，
  // 左侧工具条、右侧配置区与操作按钮都会重建，功能与拆分前一致。
  let isWater = S.ecoView === 'water';
  // 左侧工具条：鱼群视图画笔分「活动区 / 热点区」两种作用对象，用顶部工具栏切换；
  // 橡皮擦除对象随当前作用对象走。水域视图只有查询/画笔/橡皮/缩放。
  // 生态化后已移除：移活跃区、通用点位、随机/固定/混合模式（热点改手涂）。
  const toolButtons = {};
  const toolBtn = (key, label, title, onclick) => (toolButtons[key] = h('button', { type: 'button', title, 'aria-label': label, onclick }, svg(SVG[key], 18)));
  const toolbar = h('div', { class: 'zmap-tools' });
  function renderToolbar() {
    for (const k of Object.keys(toolButtons)) delete toolButtons[k];
    toolbar.replaceChildren(
      toolBtn('select', '查询', '鼠标箭头（V，默认）：配合右侧「鱼种 / 鱼饵」页，点地图有效格打开鱼情浮框；右侧选中鱼时查它的适口饵排名，选中饵时查该饵的鱼，都没选则显示本格全部鱼', () => setTool('select')),
      toolBtn('brush', '画笔', '画笔：按住拖动涂色（B）；作用对象由顶部「活动区/热点区」视图决定', () => setTool('brush')),
      toolBtn('erase', '橡皮', '橡皮：擦除当前作用对象的格子（E）', () => setTool('erase')),
      !isWater ? toolBtn('pan', '移动', '移动地图（H）', () => setTool('pan')) : null,
      !isWater ? toolBtn('pin', '证据点位', '左键标注这条鱼的官服证据点位（白心黑环，纯视觉），右键取消；每条鱼独立', () => setTool('pin')) : null,
      !isWater ? toolBtn('inspect', '鱼情查看', '点一个格子打开可拖动的鱼情浮框（同鼠标箭头）；右侧鱼饵页选饵、鱼种页选鱼都会改变浮框内容', () => setTool('inspect')) : null,
      h('hr'),
      !isWater ? h('button', { type: 'button', title: '显示/隐藏选中鱼的热点区', 'aria-label': '显示/隐藏选中鱼的热点区', class: S.showZones ? 'on' : '', onclick: (e) => {
        S.showZones = !S.showZones; e.currentTarget.classList.toggle('on', S.showZones); drawActive();
      } }, svg(SVG.eye, 18)) : null,
      h('button', { type: 'button', title: '放大', 'aria-label': '放大', onclick: () => zoomBy(1.35) }, svg(SVG.plus, 18)),
      h('button', { type: 'button', title: '缩小', 'aria-label': '缩小', onclick: () => zoomBy(1 / 1.35) }, svg(SVG.minus, 18)),
      h('button', { type: 'button', title: '看全图', 'aria-label': '看全图', onclick: fit }, svg(SVG.fit, 18)));
    for (const [k, b] of Object.entries(toolButtons)) b.classList.toggle('on', k === S.tool);
  }
  renderToolbar();
  // 画笔大小紧贴工具栏下方，两页共用同一组笔刷；切换页面时保留上次选择。
  const sizeButtons = {};
  const brushBox = h('div', { class: 'zmap-brush' },
    h('div', { class: 'zmap-brush-label', text: '画笔大小' }),
    h('div', { class: 'zmap-brush-grid' }, ...RADII.map((r) => (
      sizeButtons[r] = h('button', {
        type: 'button', class: r === S.radius ? 'on' : '',
        title: r === 0 ? '单格：逐格描边 / 微调' : `半径 ${r} 米`,
        'aria-label': r === 0 ? '单格' : `${r} 米`,
        onclick: () => setRadius(r),
      }, r === 0 ? '单格' : String(r))
    ))));
  const leftBar = h('div', { class: 'zmap-left' }, toolbar, brushBox);
  const status = h('div', { class: 'zmap-status' }, readout);
  // 右侧操作栏：保存/清空等按钮与左侧工具栏对称，不占详情面板空间。
  const actions = h('div', { class: 'zmap-actions' });
  const mapBox = h('div', { class: 'zmap-canvas' }, stage, leftBar, actions, status);
  // 主视图顶部工具栏：活动区 / 热点区 / 水域，切换各自的左工具栏、右配置区与操作按钮。
  const viewBtns = {};
  const VIEW_DEFS = [
    ['activity', '活动区', SVG.fishSingle, '一条描边的鱼：涂/擦鱼的活动分布格（区域模式）'],
    ['hotspot', '热点区', SVG.fishDouble, '两条重叠的描边的鱼：涂/擦零和聚团热点格'],
    ['water', '水域', SVG.water, '标出河、海、池塘和断头河，决定全域鱼落点范围'],
  ];
  const viewBar = h('div', { class: 'zmap-viewbar' },
    h('span', { class: 'zmap-viewbar-title', text: '生态编辑器' }),
    ...VIEW_DEFS.map(([k, label, icon, title]) =>
      (viewBtns[k] = h('button', { type: 'button', title, 'aria-label': label, onclick: () => switchView(k, true) }, svg(icon, 16), h('span', { text: label })))),
    h('span', { class: 'grow' }),
    h('span', { class: 'muted small', text: '切换对象后，左侧工具、右侧配置与操作按钮随之切换' }));
  function paintViewBar() {
    for (const [k, b] of Object.entries(viewBtns)) b.classList.toggle('on', k === S.ecoView);
  }
  // 鱼情浮框：浮在地图上方，可任意拖动、可关闭，不再切换主视图。
  const inspectBox = h('div', {
    class: 'card zmap-float',
    style: { display: 'none', position: 'fixed', zIndex: '9999', width: 'min(430px, calc(100vw - 32px))', maxHeight: 'min(70vh, 720px)',
      left: 'auto', right: '20px', top: '88px', boxShadow: '0 12px 36px rgba(0,0,0,.35)', overflow: 'hidden' },
  });
  function setRadius(r) {
    S.radius = LAST_RADIUS = Number(r);
    for (const [k, b] of Object.entries(sizeButtons)) b.classList.toggle('on', Number(k) === S.radius);
    drawAll();
  }

  // ---------- 视图 ----------
  function applyView() {
    const v = S.view, w = stage.clientWidth || 1, hh = stage.clientHeight || 1;
    v.k = Math.min(12, Math.max(Math.min(w, hh) / SIZE, v.k));
    const sw = SIZE * v.k;
    v.tx = sw <= w ? (w - sw) / 2 : Math.min(0, Math.max(w - sw, v.tx));
    v.ty = sw <= hh ? (hh - sw) / 2 : Math.min(0, Math.max(hh - sw, v.ty));
    inner.style.transform = `translate(${v.tx}px,${v.ty}px) scale(${v.k})`;
  }
  function fit() { S.view = { tx: 0, ty: 0, k: 0 }; applyView(); }
  function zoomAt(sx, sy, f) {
    const v = S.view, px = (sx - v.tx) / v.k, py = (sy - v.ty) / v.k;
    v.k *= f; applyView(); v.tx = sx - px * v.k; v.ty = sy - py * v.k; applyView();
  }
  function zoomBy(f) { zoomAt(stage.clientWidth / 2, stage.clientHeight / 2, f); }
  const stagePos = (e) => { const r = stage.getBoundingClientRect(), v = S.view; return [(e.clientX - r.left - v.tx) / v.k, (e.clientY - r.top - v.ty) / v.k]; };
  new ResizeObserver(() => { if (!stage.clientWidth) return; if (!S.fitted) { S.fitted = true; fit(); } else applyView(); }).observe(stage);

  // ---------- 绘制 ----------
  const ctx = (cv) => { const g = cv.getContext('2d'); g.clearRect(0, 0, SIZE, SIZE); return g; };
  function cellRect(gx, gz) {
    const [ax, az] = toImg(gx * CELL, gz * CELL);
    const [bx, bz] = toImg((gx + 1) * CELL, (gz + 1) * CELL);
    return [Math.min(ax, bx), Math.min(az, bz), Math.abs(bx - ax), Math.abs(bz - az)];
  }
  function drawGridLines() {
    const g = ctx(cvGrid);
    if (!S.imgOk) return;
    const [ax, az] = toWorld(0, 0), [bx, bz] = toWorld(SIZE, SIZE);
    const gx0 = Math.floor(Math.min(ax, bx) / 40), gx1 = Math.ceil(Math.max(ax, bx) / 40);
    const gz0 = Math.floor(Math.min(az, bz) / 40), gz1 = Math.ceil(Math.max(az, bz) / 40);
    g.font = 'bold 30px Consolas,monospace';
    for (let gx = gx0; gx <= gx1; gx++) {
      const x = toImg(gx * 40, 0)[0], major = gx % 5 === 0;
      g.strokeStyle = major ? 'rgba(66,184,255,.35)' : 'rgba(66,184,255,.10)'; g.lineWidth = major ? 2 : 1;
      g.beginPath(); g.moveTo(x, 0); g.lineTo(x, SIZE); g.stroke();
      if (major) { g.fillStyle = 'rgba(170,215,245,.85)'; g.fillText(r0(hud(gx * 40, 0)[0]), Math.min(x + 6, SIZE - 80), 34); }
    }
    for (let gz = gz0; gz <= gz1; gz++) {
      const y = toImg(0, gz * 40)[1], major = gz % 5 === 0;
      g.strokeStyle = major ? 'rgba(66,184,255,.35)' : 'rgba(66,184,255,.10)'; g.lineWidth = major ? 2 : 1;
      g.beginPath(); g.moveTo(0, y); g.lineTo(SIZE, y); g.stroke();
      if (major) { g.fillStyle = 'rgba(170,215,245,.85)'; g.fillText(r0(hud(0, gz * 40)[1]), 8, Math.min(y - 6, SIZE - 8)); }
    }
  }
  function drawPaint() {
    const g = ctx(cvPaint);
    if (!S.imgOk || isWater) return; // 水域画笔页不叠鱼群涂色，避免互相干扰
    for (const key of S.sel) {
      const cfg = S.cfg.get(key);
      if (!cfg || cfg.mode !== 'area') continue;
      const [r, gg, b] = hexToRgb(cfg.color);
      for (const [ck, w] of cfg.cells) {
        const [gx, gz] = ck.split(',').map(Number);
        const [x, y, wpx, hpx] = cellRect(gx, gz);
        g.fillStyle = `rgba(${r},${gg},${b},${alphaOf(w) / 255})`;
        g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1));
        // 区域边框高亮：低权重鱼填充几乎透明，给每个涂色格描边，让整块区域轮廓可见。
        // 只描外边界（相邻格不重复描），线宽随缩放保持可读。
        g.strokeStyle = `rgba(${r},${gg},${b},0.9)`;
        g.lineWidth = Math.max(1, Math.min(3, wpx / 24));
        // cellRect 已按屏幕方向取 min/max；世界 Z 翻转，gz+1 在屏幕上方。
        const has = (dx, dz) => cfg.cells.has((gx + dx) + ',' + (gz + dz));
        const x2 = x + Math.max(wpx, 1), y2 = y + Math.max(hpx, 1);
        g.beginPath();
        if (!has(0, 1)) { g.moveTo(x, y); g.lineTo(x2, y); }       // 上边
        if (!has(0, -1)) { g.moveTo(x, y2); g.lineTo(x2, y2); }   // 下边
        if (!has(-1, 0)) { g.moveTo(x, y); g.lineTo(x, y2); }     // 左边
        if (!has(1, 0)) { g.moveTo(x2, y); g.lineTo(x2, y2); }    // 右边
        g.stroke();
      }
    }
  }
  // 水域标记：固定四色；水域页用实色+水深 alpha（0~255，1 单位=1米）加细边，
  // 鱼群页则用斜线纹理叠加，避免和鱼群涂色混淆。
  let waterHatch = null;
  function hatchOf(g) {
    if (waterHatch) return waterHatch;
    const c = document.createElement('canvas');
    c.width = c.height = 8;
    const h = c.getContext('2d');
    h.strokeStyle = 'rgba(255,255,255,.42)';
    h.lineWidth = 1.2;
    h.beginPath(); h.moveTo(-2, 6); h.lineTo(6, -2); h.moveTo(2, 10); h.lineTo(10, 2); h.stroke();
    waterHatch = g.createPattern(c, 'repeat');
    return waterHatch;
  }
  function drawWater() {
    const g = ctx(cvWater);
    // 水域页始终显示水域；鱼群页由右侧「显示水域」按钮控制。
    if (!S.imgOk || (!isWater && !S.waterVisible)) return;
    const hatch = isWater ? null : hatchOf(g);
    for (const [ck, v] of S.water) {
      const [gx, gz] = ck.split(',').map(Number);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      const [r, gg, b] = hexToRgb(WATER_COLOR[v.kind] || WATER_COLOR.river);
      const a = Math.max(0, Math.min(255, Number(v.depth) || 0));
      g.fillStyle = `rgba(${r},${gg},${b},${(isWater ? a : Math.round(a * 0.4)) / 255})`;
      g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1));
      if (hatch) { g.fillStyle = hatch; g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1)); }
    }
    // 水域范围边框：只描整片水域的外轮廓，而不是逐格 strokeRect（那样内部
    // 会形成网格线，反而看不出整块范围）。同种水域相邻不描；异种水域交界
    // 只从 key 较小的一侧描一次，避免两条边叠色。鱼群页纹理模式下边框稍淡。
    g.lineJoin = 'round';
    for (const [ck, v] of S.water) {
      const [gx, gz] = ck.split(',').map(Number);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      const x2 = x + Math.max(wpx, 1), y2 = y + Math.max(hpx, 1);
      const [r, gg, b] = hexToRgb(WATER_COLOR[v.kind] || WATER_COLOR.river);
      const edge = (dx, dz) => {
        const nk = (gx + dx) + ',' + (gz + dz), nv = S.water.get(nk);
        return !nv || (nv.kind !== v.kind && ck < nk);
      };
      g.strokeStyle = `rgba(${r},${gg},${b},${isWater ? 0.95 : 0.7})`;
      g.lineWidth = Math.max(2, Math.min(5, Math.max(wpx, 1) / 8));
      g.beginPath();
      if (edge(0, 1)) { g.moveTo(x, y); g.lineTo(x2, y); }       // 上边（世界 Z 翻转）
      if (edge(0, -1)) { g.moveTo(x, y2); g.lineTo(x2, y2); }   // 下边
      if (edge(-1, 0)) { g.moveTo(x, y); g.lineTo(x, y2); }     // 左边
      if (edge(1, 0)) { g.moveTo(x2, y); g.lineTo(x2, y2); }    // 右边
      g.stroke();
    }
  }
  // 热点区：只画当前选中鱼的手涂格 zoneCells。颜色用该鱼自身颜色，
  // 实线描边 + 中等填充，与半透明的活动区涂色区分开。不再有自动方块/重掷快照。
  const zoneColor = (key) => (S.cfg.get(key)?.color || autoColor(key));
  function drawActive() {
    const g = ctx(cvActive);
    if (!S.imgOk || !S.showZones || !S.sel.size || isWater) return;
    for (const key of S.sel) {
      const cfg = S.cfg.get(key);
      if (!cfg || !cfg.zoneCells || !cfg.zoneCells.size || cfg.zoneEnabled === false) continue;
      const [r, gg, b] = hexToRgb(zoneColor(key));
      g.fillStyle = `rgba(${r},${gg},${b},0.34)`;
      g.strokeStyle = `rgba(${r},${gg},${b},0.98)`;
      g.lineWidth = 3;
      for (const ck of cfg.zoneCells) {
        const [gx, gz] = splitCK(ck);
        const [x, y, wpx, hpx] = cellRect(gx, gz);
        g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1));
        g.strokeRect(x + 1, y + 1, Math.max(wpx - 2, 1), Math.max(hpx - 2, 1));
      }
    }
    // 证据点位：每条鱼自身的视觉标记（白心黑环），只画当前选中鱼，不再按组共享，
    // 也不再有全域鱼通用点位（绿色）。不承载任何排队/选块逻辑。
    const pins = new Set();
    for (const key of S.sel) for (const ck of (S.cfg.get(key)?.points || [])) pins.add(ck);
    for (const ck of pins) {
      const [gx, gz] = splitCK(ck);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      const cx = x + wpx / 2, cy = y + hpx / 2;
      const rad = Math.max(5, Math.min(wpx, hpx) * 0.32);
      g.beginPath(); g.arc(cx, cy, rad, 0, Math.PI * 2);
      g.fillStyle = '#ffffff'; g.fill();
      g.lineWidth = 3; g.strokeStyle = '#111827'; g.stroke();
    }
  }
  function drawTop(pos) {
    const g = ctx(cvTop);
    if (!S.imgOk) return;
    // 当前画笔圆圈（米→像素）；鱼群/水域共用 S.radius。
    if (pos && (S.tool === 'brush' || S.tool === 'erase')) {
      const [wx, wz] = toWorld(pos[0], pos[1]);
      const [px, py] = toImg(wx, wz);
      const cfg = S.active ? S.cfg.get(S.active) : null;
      const col = S.tool === 'erase' ? '#ffffff' : isWater
        ? WATER_COLOR[S.waterKind === 'erase' ? 'river' : S.waterKind] : (cfg ? cfg.color : '#ffbb55');
      g.strokeStyle = col; g.lineWidth = 3; g.setLineDash([8, 5]);
      if (S.radius <= 0) {
        // 单格模式：光标下的 8m 格轮廓，方便贴着河岸一格一格描。
        const [x, y, wpx, hpx] = cellRect(Math.floor(wx / CELL), Math.floor(wz / CELL));
        g.strokeRect(x + 1, y + 1, Math.max(wpx - 2, 1), Math.max(hpx - 2, 1));
      } else {
        g.beginPath(); g.arc(px, py, S.radius * P.scale, 0, Math.PI * 2); g.stroke();
      }
      g.setLineDash([]);
    }
    // 点位列表联动：鼠标停在某一行时，在地图上给对应格画高亮指示框 + 十字准星。
    if (S.hoverPoint) {
      const [gx, gz] = S.hoverPoint.split(',').map(Number);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      const cx = x + wpx / 2, cy = y + hpx / 2;
      g.save();
      g.shadowColor = '#ffe14d'; g.shadowBlur = 12;
      g.strokeStyle = '#ffe14d'; g.lineWidth = Math.max(2, Math.min(4, wpx / 16));
      g.strokeRect(x - 1, y - 1, Math.max(wpx, 1) + 2, Math.max(hpx, 1) + 2);
      g.setLineDash([6, 5]); g.lineWidth = 1.5;
      g.beginPath(); g.moveTo(0, cy); g.lineTo(SIZE, cy); g.moveTo(cx, 0); g.lineTo(cx, SIZE); g.stroke();
      g.restore();
    }
  }
  const drawAll = (pos) => { drawGridLines(); drawWater(); drawPaint(); drawActive(); drawTop(pos); };

  // ---------- 涂色 ----------
  // 画笔命中格子只算一次，再同步写到所有选中的鱼；擦除只作用于已涂过的区域鱼。
  // 每条鱼用「自己的默认权重」cfg.weight 落格，绝不用全局统一值——多选时各鱼权重不同。
  // touched=false 的配置只是选中查看属性时生成的占位，保存时会跳过。
  let refreshProps = () => {};
  let refreshList = () => {};
  let refreshZoneSec = () => {};

  // 分组：同组区域鱼视为同一"科"，共用涂色格与热点格。空组 = 独立鱼。
  // 拆组时只清组归属、不清该鱼已有数据；加入已有组时自动继承组内数据。
  function groupOf(key) { return ((S.cfg.get(key)?.group || '') + '').trim(); }
  function fishInGroup(name) {
    return (roster || []).filter((f) => ((S.cfg.get(f.fish_key)?.group || '') + '').trim() === name).map((f) => f.fish_key);
  }
  function groupPeers(keys) {
    const out = [...new Set(keys)];
    const groups = new Set(out.map(groupOf).filter(Boolean));
    for (const g of groups) for (const k of fishInGroup(g)) out.push(k);
    return [...new Set(out)];
  }
  // 热点开关即时写库（zone_enabled），不做重掷：热点恒按手涂格生效。
  async function setZoneEnabled(key, enabled) {
    const cfg = S.cfg.get(key) || freshCfg(key);
    cfg.zoneEnabled = enabled; cfg.touched = true; S.cfg.set(key, cfg);
    markDirty(); drawProps(); drawActive(); updateSideStats();
    refreshInspectIfOpen();
    toast(enabled ? '已开启这条鱼的热点区（按手涂格聚团）' : '已关闭这条鱼的热点区');
  }
  // 单鱼热点倍率：写 fish_active_boost 真源（保留稀有度分档），只丢缓存不重掷。
  async function saveBoost(key, value) {
    let v = Math.max(1, Number(value) || 1);
    const cfg = S.cfg.get(key);
    if (cfg && cfg.zoneCells.size && cfg.zoneEnabled !== false) {
      const floor = hotspotFloorInfo(cfg, cfg.zoneCells, v);
      if (!floor.ok) {
        v = Math.max(1, floor.cap);
        warnHotspotFloor('boost', floor.cap);
      }
    }
    try {
      await post('/api/fish/paint/boost', { loc, fish_key: key, boost: v });
      S.boosts[key] = { boost: v, source: String(((S.boosts || {})[key] || {}).source || 'manual') };
      refreshInspectIfOpen();
      toast('热点倍率已保存');
      return v;
    } catch (e) { toast(errText(e), 'bad'); return null; }
  }
  // 热点格合法性：区域鱼只能落在自己活动区内，且不能覆盖整块活动区（至少留 1 格）；
  // 全域/深水鱼只能落在已涂水域格（未涂水域视为全图水域，不限制）。
  function hotspotCellAllowed(cfg, ck) {
    if (cfg.mode === 'area') return cfg.cells.has(ck);
    if (S.water.size > 0) {
      const water = S.water.get(ck);
      if (!water || Number(water.depth) <= 0) return false;
      if (cfg.mode === 'deep' && Number(water.depth) < Number(cfg.deep_min_m || 8)) return false;
      return true;
    }
    return true; // 未涂水域 → 全图皆水域
  }
  // 倍率真源（不做「无热点显示 1」的展示修正），校验一律用这个值。
  function rawBoostOf(key) {
    const d = (S.boosts || {})[key];
    const b = Number(d && d.boost);
    return Number.isFinite(b) && b > 0 ? b : 1;
  }
  // 活动区 S / 热点 Sh / 非热点最低基础权重 minCold，及对应的倍率上限。
  function hotspotFloorInfo(cfg, zoneSet, boost) {
    const set = zoneSet || cfg.zoneCells;
    const b = Math.max(1, Number(boost) || 1);
    let total = 0, hot = 0, minCold = 0, sampleHot = 0;
    if (cfg.mode === 'area' && cfg.cells.size) {
      for (const [ck, w0] of cfg.cells) {
        const w = Number(w0) || 0;
        total += w;
        if (set.has(ck)) { hot += w; if (!sampleHot) sampleHot = w; }
        else if (!minCold || w < minCold) minCold = w;
      }
    } else {
      minCold = sampleHot = clampW(cfg.weight);
      const eligible = new Set([...S.water.entries()]
        .filter(([, water]) => Number(water.depth) > 0 && (cfg.mode !== 'deep' || Number(water.depth) >= Number(cfg.deep_min_m || 8)))
        .map(([ck]) => ck));
      const waterCount = eligible.size || (!S.water.size ? 128 * 128 : 0);
      let hotCount = 0;
      for (const ck of set) if (eligible.has(ck)) hotCount++;
      total = minCold * waterCount;
      hot = minCold * hotCount;
    }
    if (!(hot > 0) || !(total > hot) || !(minCold > 0)) {
      return { ok: true, set: b, cap: Infinity, eff: b, total, hot, minCold, sampleHot, cold: 1, hotWeight: r2n(sampleHot * b), coldWeight: r2n(minCold) };
    }
    const cap = hotspotCap(total, hot, minCold);
    const eff = Math.max(1, Math.min(b, cap));
    const cold = r2n(Math.max(0, (total - eff * hot) / (total - hot)));
    return { ok: b <= cap + 1e-9, set: b, cap, eff, total, hot, minCold, sampleHot, cold,
      hotWeight: r2n(sampleHot * eff), coldWeight: r2n(minCold * cold) };
  }
  // 同一笔画里可能命中多格，提示节流以免刷屏。
  function warnHotspotFloor(kind, cap) {
    const now = (typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now();
    if (now - (S.lastFloorToast || 0) < 1600) return;
    S.lastFloorToast = now;
    if (kind === 'boost') toast(`倍率上限 ${r2n(cap)}：再高会让非热点格权重低于 1，已自动设为 ${r2n(cap)}`, 'bad');
    else toast(`热点区已达下限：再涂会让非热点格权重低于 1（当前最多 ${r2n(cap)} 倍），请先减少热点格`, 'bad');
  }

  function hitsAt(pos, radius = S.radius) {
    const [wx, wz] = toWorld(pos[0], pos[1]);
    if (radius <= 0) return [cellKey(Math.floor(wx / CELL), Math.floor(wz / CELL))];
    const gx0 = Math.floor((wx - radius) / CELL), gx1 = Math.floor((wx + radius) / CELL);
    const gz0 = Math.floor((wz - radius) / CELL), gz1 = Math.floor((wz + radius) / CELL);
    const r2 = radius * radius;
    const hits = [];
    for (let gx = gx0; gx <= gx1; gx++) {
      for (let gz = gz0; gz <= gz1; gz++) {
        const cx = (gx + 0.5) * CELL, cz = (gz + 0.5) * CELL;
        if ((cx - wx) ** 2 + (cz - wz) ** 2 <= r2) hits.push(cellKey(gx, gz));
      }
    }
    return hits;
  }
  // 水域涂色与鱼画笔共用笔画命中格；颜色固定四选一，alpha 即水深（米）。
  function paintWater(pos, erase) {
    const kind = S.waterKind === 'erase' || erase ? 'erase' : S.waterKind;
    let changed = false;
    for (const ck of hitsAt(pos, S.radius)) {
      const [gx, gz] = ck.split(',').map(Number);
      if (Math.abs(gx) > CELL_ABS_MAX || Math.abs(gz) > CELL_ABS_MAX) continue;
      if (kind === 'erase') {
        if (S.water.delete(ck)) changed = true;
      } else {
        const prev = S.water.get(ck);
        const depth = Math.max(1, Math.min(255, Math.round(S.waterDepth)));
        if (!prev || prev.kind !== kind || prev.depth !== depth) {
          S.water.set(ck, { kind, depth });
          changed = true;
        }
      }
    }
    if (changed) { S.waterDirty = true; updateSideStats(); }
  }
  // 证据点位标注：每条鱼自身的纯视觉标记（白心黑环），左键加、右键/Alt 减。
  // 不再限制区域模式、不再同科共享；所有鱼（全域/深水/区域）都能标。
  function paintPin(pos, erase) {
    const selected = S.sel.size ? [...S.sel] : (S.active ? [S.active] : []);
    const keys = selected.filter((k) => S.cfg.has(k));
    if (!keys.length) { toast('先在右侧选中一条鱼，再标注证据点位', 'bad'); return; }
    let changed = false;
    for (const ck of hitsAt(pos, 0)) {
      const [gx, gz] = splitCK(ck);
      if (Math.abs(gx) > CELL_ABS_MAX || Math.abs(gz) > CELL_ABS_MAX) continue;
      for (const key of keys) {
        const cfg = S.cfg.get(key);
        if (erase) {
          if (cfg.points.delete(ck)) { cfg.touched = true; changed = true; }
        } else if (!cfg.points.has(ck)) {
          cfg.points.add(ck); cfg.touched = true; changed = true;
        }
      }
    }
    if (changed) { markDirty(); drawActive(); refreshProps(); updateSideStats(); }
  }
  function paintAt(pos, erase) {
    const selected = S.sel.size ? [...S.sel] : (S.active ? [S.active] : []);
    // 选了分组的鱼共用绘制区域：涂其中一条会同步写到同组所有鱼。
    const keys = groupPeers(selected);
    if (!keys.length) return;
    const srcGroup = groupOf(selected[0] || keys[0]);
    const hits = hitsAt(pos);
    let changed = false;
    let blockedCap = Infinity;
    for (const key of keys) {
      let cfg = S.cfg.get(key);
      if (!cfg) {
        if (erase) continue;
        cfg = freshCfg(key);
        if (srcGroup) cfg.group = srcGroup;
        S.cfg.set(key, cfg);
      }
      let fishChanged = false;
      if (S.brushScope === 'hotspot') {
        // 热点区画笔：写/擦 zoneCells，带水域与活动区约束。
        for (const ck of hits) {
          if (erase) {
            if (cfg.zoneCells.delete(ck)) fishChanged = true;
          } else {
            if (!hotspotCellAllowed(cfg, ck)) continue;
            // 区域鱼 hotspot 不得覆盖整块活动区：涂满前至少留 1 格。
            if (cfg.mode === 'area' && !cfg.zoneCells.has(ck) && cfg.zoneCells.size + 1 >= cfg.cells.size) continue;
            if (!cfg.zoneCells.has(ck)) {
              // 最低权重硬约束：按这条鱼的真实倍率试算，冷格会低于 1 就不让涂。
              const trial = new Set(cfg.zoneCells); trial.add(ck);
              const floor = hotspotFloorInfo(cfg, trial, rawBoostOf(key));
              if (!floor.ok) { blockedCap = Math.min(blockedCap, floor.cap); continue; }
              cfg.zoneCells.add(ck);
              // 涂热点即启用热点区，和涂活动区自动切区域模式一致；
              // 否则新建配置默认 zone_enabled=false，涂了格也不生效。
              cfg.zoneEnabled = true;
              fishChanged = true;
            }
          }
        }
      } else {
        // 活动区画笔：写/擦分布格；涂色自动切到区域模式。
        if (!erase && cfg.mode !== 'area') { cfg.mode = 'area'; cfg.zoneEnabled = true; fishChanged = true; }
        if (cfg.mode !== 'area') continue;
        const w = clampW(cfg.weight);
        for (const ck of hits) {
          if (erase) {
            // 擦活动区时同步擦掉落在被删格上的热点，避免区域鱼热点越界。
            if (cfg.cells.delete(ck)) { cfg.zoneCells.delete(ck); fishChanged = true; }
          } else if (cfg.cells.get(ck) !== w) { cfg.cells.set(ck, w); fishChanged = true; }
        }
      }
      if (fishChanged) { cfg.touched = true; changed = true; }
    }
    if (changed) {
      markDirty(); drawActive(); updateSideStats();
      if (S.brushScope === 'hotspot') scheduleBoostRefresh();
    }
    if (Number.isFinite(blockedCap)) warnHotspotFloor('cell', blockedCap);
  }

  function freshCfg(key) {
    const preset = fishPresetW.get(key);
    const init = preset ? preset : Math.max(1, Math.round(W_MAX / 2));
    return { mode: 'global', weight: clampW(init), color: autoColor(key), deep_min_m: 8, cells: new Map(), zoneCells: new Set(), touched: false, persisted: false, group: '', zoneEnabled: false, points: new Set() };
  }

  // ---------- 交互 ----------
  if (canDraw) {
    stage.addEventListener('contextmenu', (e) => e.preventDefault());
    // 右侧鱼饵页的饵条目可直接拖到地图格：放开即查该饵在此格的鱼情。
    stage.addEventListener('dragover', (e) => { if (!isWater) e.preventDefault(); });
    stage.addEventListener('drop', (e) => {
      e.preventDefault();
      if (isWater || !S.imgOk) return;
      const bait = readDragBait(e);
      if (!bait) return;
      const pos = stagePos(e);
      const [wx, wz] = toWorld(pos[0], pos[1]);
      queryCell(Math.floor(wx / CELL), Math.floor(wz / CELL), bait);
    });
    stage.addEventListener('wheel', (e) => { e.preventDefault(); const r = stage.getBoundingClientRect(); zoomAt(e.clientX - r.left, e.clientY - r.top, Math.pow(1.0015, -e.deltaY)); }, { passive: false });
    stage.addEventListener('pointerdown', (e) => {
      if (!S.imgOk) return;
      e.preventDefault();
      try { stage.setPointerCapture(e.pointerId); } catch (err) { /* 忽略失效指针 */ }
      const pos = stagePos(e);
      // 水域画笔页只有画笔/橡皮：左/右键一律画水域，只有中键平移。
      // 把水域判断放在最前，杜绝残留工具状态把水域点击拦成鱼群选鱼提示。
      if (isWater) {
        if (e.button === 1) { S.stroke = { pan: true, sx: e.clientX, sy: e.clientY, tx: S.view.tx, ty: S.view.ty }; return; }
        S.stroke = { water: true, erase: e.button === 2 || e.altKey || S.tool === 'erase' || S.waterKind === 'erase' };
        paintWater(pos, S.stroke.erase);
        drawAll(pos);
        const kind = WATER.find((w) => w.key === S.waterKind);
        readout.textContent = `${S.stroke.erase ? '擦除水域' : '水域涂色'}：${S.water.size} 格 · ${S.stroke.erase ? '移除' : (kind ? kind.label + ' · 水深 ' + S.waterDepth + 'm（alpha ' + S.waterDepth + '）' : '')}`;
        return;
      }
      if (e.button === 1 || S.tool === 'pan') { S.stroke = { pan: true, sx: e.clientX, sy: e.clientY, tx: S.view.tx, ty: S.view.ty }; return; }
      if (S.tool === 'inspect' || S.tool === 'select') {
        if (e.button === 2 || e.altKey) return;
        const [wx, wz] = toWorld(pos[0], pos[1]);
        queryCell(Math.floor(wx / CELL), Math.floor(wz / CELL));
        return;
      }
      if (S.tool === 'pin') {
        S.stroke = { pin: true, erase: e.button === 2 || e.altKey };
        paintPin(pos, S.stroke.erase);
        const n = (S.sel.size ? [...S.sel] : (S.active ? [S.active] : []))
          .reduce((a, k) => a + (S.cfg.get(k)?.points.size || 0), 0);
        readout.textContent = `证据点位：${S.stroke.erase ? '移除' : '标注'} · ${n} 格（${S.stroke.erase ? '右键' : '左键'}拖动，每条鱼独立）`;
        drawAll(pos);
        return;
      }
      S.stroke = { paint: true, erase: S.tool === 'erase' || e.altKey };
      paintAt(pos, S.stroke.erase);
      refreshProps(); refreshList();
      drawAll(pos);
    });
    stage.addEventListener('pointermove', (e) => {
      if (!S.imgOk) return;
      const pos = stagePos(e);
      const st = S.stroke;
      if (st && st.pan) { S.view.tx = st.tx + (e.clientX - st.sx); S.view.ty = st.ty + (e.clientY - st.sy); applyView(); return; }
      if (st && st.water) {
        paintWater(pos, st.erase);
        drawAll(pos);
        const kind = WATER.find((w) => w.key === S.waterKind);
        readout.textContent = `${st.erase ? '擦除水域' : '水域涂色'}：${S.water.size} 格 · ${st.erase ? '移除' : (kind ? kind.label + ' · 水深 ' + S.waterDepth + 'm（alpha ' + S.waterDepth + '）' : '')}`;
        return;
      }
      if (st && st.pin) {
        paintPin(pos, st.erase);
        const n = (S.sel.size ? [...S.sel] : (S.active ? [S.active] : []))
          .reduce((a, k) => a + (S.cfg.get(k)?.points.size || 0), 0);
        readout.textContent = `证据点位：${st.erase ? '移除' : '标注'} · ${n} 格（停手自动保存）`;
        drawAll(pos);
        return;
      }
      if (st && st.paint) {
        paintAt(pos, st.erase);
        drawAll(pos);
        const keys = groupPeers(S.sel.size ? [...S.sel] : (S.active ? [S.active] : []));
        if (S.brushScope === 'hotspot') {
          const zones = keys.reduce((n, k) => n + (S.cfg.get(k)?.zoneCells.size || 0), 0);
          readout.textContent = `热点区${st.erase ? '擦除中' : '涂色中'}：${zones} 格 · ${keys.length} 条鱼（基础权重 × 热点倍率在右侧属性栏设置）`;
        } else {
          const cells = keys.reduce((n, k) => n + (S.cfg.get(k)?.cells.size || 0), 0);
          const ws = [...new Set(keys.map((k) => clampW(S.cfg.get(k)?.weight ?? 1)))].sort((a, b) => a - b);
          const weightText = ws.length === 1 ? `w${ws[0]}（alpha ${alphaOf(ws[0])}）` : `各鱼默认权重 ${ws.map((v) => 'w' + v).join('/')}`;
          readout.textContent = `活动区${st.erase ? '擦除中' : '涂色中'}：${cells} 格 · ${weightText} · ${keys.length} 条鱼`;
        }
        return;
      }
      drawAll(pos);
      if (isWater) {
        // 水域画笔不依赖选鱼；状态栏只报水域格数，绝不显示鱼群页的选鱼提示。
        const kind = WATER.find((w) => w.key === S.waterKind);
        readout.textContent = `水域涂色：${S.water.size} 格 · ${S.tool === 'erase' || S.waterKind === 'erase' ? '擦除' : (kind ? kind.label + ' · 水深 ' + S.waterDepth + 'm' : '拖动绘制')}`;
      } else {
        const [wx, wz] = toWorld(pos[0], pos[1]);
        const [hx, hz] = hud(wx, wz);
        if (S.tool === 'select' || S.tool === 'inspect') {
          const focus = S.rightTab === 'bait'
            ? (S.baitPage.selected ? `鱼饵：${S.baitPage.selected.name_zh || S.baitPage.selected.item_id}` : '未选鱼饵 → 点格显示本格全部鱼')
            : (S.active ? `鱼种：${fishName.get(S.active) || S.active}` : '未选鱼种 → 点格显示本格全部鱼');
          readout.textContent = `查询：映射 ${r0(hx)}:${r0(hz)} · ${focus} · 点格子打开鱼情浮框`;
        } else {
          readout.textContent = S.active ? `当前鱼：${fishName.get(S.active) || S.active} · 游戏坐标 ${r0(hx)}:${r0(hz)}` : '先在右边选一条鱼';
        }
      }
    });
    const finish = () => {
      S.stroke = null;
      drawAll();
    };
    stage.addEventListener('pointerup', finish);
    stage.addEventListener('pointercancel', finish);
    stage.addEventListener('pointerleave', () => { if (!S.stroke) drawAll(); });
    const onKey = (e) => {
      if (document.querySelector('.overlay')) return;
      const tag = (document.activeElement && document.activeElement.tagName) || '';
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || e.ctrlKey || e.metaKey) return;
      const k = e.key.toLowerCase();
      const t = { v: 'select', i: 'inspect', b: 'brush', e: 'erase', h: 'pan', p: 'pin' }[k];
      // 水域画笔只有画笔/橡皮/移动；不再有移活跃区/通用点位工具。
      if (t && !(isWater && t === 'pan')) { setTool(t); e.preventDefault(); }
    };
    document.addEventListener('keydown', onKey);
    // 离开页面时立即摘掉全局快捷键，避免旧实例在切页后继续改工具状态。
    setPageCleanup(() => document.removeEventListener('keydown', onKey));
    img.onload = () => { S.imgOk = true; drawAll(); };
    img.onerror = () => { S.imgOk = false; mapBox.replaceChildren(callout('warn', '读不到这张地图的图片，请确认游戏路径设置正确。')); };
    img.src = webURL('/' + area.texture);
  }

  function setTool(t) {
    S.tool = t;
    for (const [k, b] of Object.entries(toolButtons)) b.classList.toggle('on', k === t);
    stage.style.cursor = t === 'select' ? 'default' : t === 'pan' ? 'grab' : t === 'erase' ? 'cell' : 'crosshair';
    drawAll();
  }

  // 切换生态编辑器视图：活动区 / 热点区 / 水域。
  // 三者共用一张地图与同一份数据（S.cfg、S.water 常驻内存），只是切换左侧工具、
  // 右侧配置区、操作按钮与默认工具；不销毁实例、不丢未保存的改动。
  function switchView(v, byUser) {
    if (v !== 'activity' && v !== 'hotspot' && v !== 'water') return;
    S.ecoView = v;
    isWater = v === 'water';
    S.mode = isWater ? 'water' : 'fish';
    S.brushScope = v === 'hotspot' ? 'hotspot' : 'activity';
    closeInspect();
    paintViewBar();
    renderToolbar();
    renderSide();
    // 默认工具：初始化/水域=鼠标箭头或画笔按各自视图；用户主动切换时一律给画笔，
    // 因为切视图通常就是要开始涂（活动区涂分布、热点区涂聚团、水域涂水面）。
    setTool(byUser ? 'brush' : (isWater ? 'brush' : 'select'));
    readout.textContent = isWater ? '当前：水域画笔（涂水面 / 水深）'
      : (v === 'hotspot' ? '当前：热点区（涂零和聚团格）' : '当前：活动区（涂鱼分布格）');
    updateSideStats();
    refreshInspectIfOpen();
  }

  // ---------- 鱼情浮框：点位鱼 / 该饵的鱼 / 该鱼的适口饵 ----------
  const inspectTierNames = ['好饵组', '中饵组', '差饵组', '不吃组', '在场鱼'];
  const inspectTierColors = ['#2ecc71', '#f1c40f', '#ff9f43', '#9ca3af', '#4d96ff'];
  const fmtW = (v) => {
    const n = Number(v);
    return Number.isFinite(n) ? n.toFixed(2) : '0.00';
  };
  const n1 = (v) => (Number.isFinite(Number(v)) ? Number(v).toFixed(1) : '0.0');
  const DRAG_BAIT = 'application/x-rf4-bait';
  function readDragBait(e) {
    try {
      const raw = e.dataTransfer && e.dataTransfer.getData(DRAG_BAIT);
      if (!raw) return null;
      const o = JSON.parse(raw);
      if (!o || !o.item_id) return null;
      return o;
    } catch (_) { return null; }
  }
  let inspectCatalogPromise = null;
  function inspectCellLabel() {
    const gx = S.inspect.gx, gz = S.inspect.gz;
    const [hx, hz] = hud((gx + 0.5) * CELL, (gz + 0.5) * CELL);
    return `格 (${gx}, ${gz}) · 映射 ${r0(hx)}:${r0(hz)}`;
  }
  function ensureInspectCatalog() {
    if (S.baitPage.categories.length) return Promise.resolve();
    if (!inspectCatalogPromise) {
      inspectCatalogPromise = api('/api/bait/categories').then((d) => {
        S.baitPage.categories = d.categories || [];
      }).finally(() => { inspectCatalogPromise = null; });
    }
    return inspectCatalogPromise;
  }
  async function fetchInspectWeights() {
    const ins = S.inspect;
    ins.loading = true;
    // 一昼夜鱼获预期按「当前查询格」算，鱼种/鱼饵两视角都要取；序号避免切格/切视角后旧结果覆盖。
    const expectSeq = ++ins.expectSeq;
    ins.expect = null;
    renderInspect();
    try {
      const q = new URLSearchParams({ loc, gx: String(ins.gx), gz: String(ins.gz) });
      let url = '/api/fish/bait-drop-weights?';
      const eq = new URLSearchParams({ loc, gx: String(ins.gx), gz: String(ins.gz) });
      if (ins.view === 'fish') {
        url = '/api/fish/fish-bait-ranks?';
        q.set('fish_key', ins.fishKey);
        eq.set('fish_key', ins.fishKey);
      } else if (ins.view === 'bait' && ins.bait) {
        q.set('bait', ins.bait);
        q.set('cat', String(ins.cat));
        q.set('sub', String(ins.sub));
        eq.set('bait', ins.bait);
      }
      if (eq.has('fish_key') || eq.has('bait')) {
        api('/api/fish/hotspot-catch-expect?' + eq.toString())
          .then((d) => { if (expectSeq === ins.expectSeq) { ins.expect = d; renderInspect(); } })
          .catch(() => { if (expectSeq === ins.expectSeq) { ins.expect = null; renderInspect(); } });
      }
      const d = await api(url + q.toString());
      ins.rows = d.rows || [];
      ins.hour = Number(d.hour) || 0;
      ins.zoneOn = !!d.zone_on;
      ins.active = !!d.active;
      ins.denomFloor = Number(d.denom_floor) || 0;
      ins.denom = Number(d.denom) || 0;
      ins.presentWeight = Number(d.present_weight) || 0;
      ins.totalWeight = Number(d.total_weight) || 0;
      ins.pointWeight = Number(d.point_weight) || 0;
      ins.total = Number(d.total) || 0;
      if (ins.view === 'bait') ins.baitName = d.bait_name || ins.baitName;
      if (ins.view === 'fish') ins.fishName = d.fish_name || ins.fishName;
    } catch (e) {
      toast(errText(e), 'bad');
      ins.rows = [];
    } finally {
      ins.loading = false;
      renderInspect();
    }
  }
  // 浮框拖动：只抓标题栏，内容区照常点击/滚动。
  function startInspectDrag(e) {
    if (e.target && e.target.closest && e.target.closest('button')) return;
    const box = inspectBox, ins = S.inspect;
    const rect = box.getBoundingClientRect();
    ins.drag = { sx: e.clientX, sy: e.clientY, left: rect.left, top: rect.top };
    box.style.left = rect.left + 'px';
    box.style.top = rect.top + 'px';
    box.style.right = 'auto';
    try { box.setPointerCapture(e.pointerId); } catch (_) { /* 忽略失效指针 */ }
    const move = (ev) => {
      if (!ins.drag) return;
      const l = Math.max(0, Math.min(window.innerWidth - 80, ins.drag.left + ev.clientX - ins.drag.sx));
      const t = Math.max(0, Math.min(window.innerHeight - 60, ins.drag.top + ev.clientY - ins.drag.sy));
      box.style.left = l + 'px';
      box.style.top = t + 'px';
    };
    const up = () => {
      ins.drag = null;
      box.removeEventListener('pointermove', move);
      box.removeEventListener('pointerup', up);
      box.removeEventListener('pointercancel', up);
    };
    box.addEventListener('pointermove', move);
    box.addEventListener('pointerup', up);
    box.addEventListener('pointercancel', up);
    e.preventDefault();
  }
  // 拖饵到浮框：直接换成该饵的鱼情，格子不变。
  inspectBox.addEventListener('dragover', (e) => e.preventDefault());
  inspectBox.addEventListener('drop', (e) => {
    e.preventDefault();
    const bait = readDragBait(e);
    if (!bait || !S.inspect.open) return;
    S.inspect.view = 'bait';
    S.inspect.bait = bait.item_id;
    S.inspect.baitName = bait.name_zh || bait.item_id;
    fetchInspectWeights();
    toast(`鱼情浮框已切换到：${S.inspect.baitName}`);
  });
  function tierHead(tier, n, unit) {
    return h('div', { style: { marginTop: tier === 0 ? '4px' : '12px' } },
      h('div', { style: { display: 'flex', justifyContent: 'space-between', alignItems: 'center' } },
        h('b', { style: { color: inspectTierColors[tier] }, text: inspectTierNames[tier] }),
        h('span', { class: 'muted small', text: `${n} ${unit}` })),
      h('div', { style: { height: '3px', background: inspectTierColors[tier], borderRadius: '2px', margin: '6px 0 8px' } }));
  }
  function renderInspect() {
    const ins = S.inspect;
    const title = ins.view === 'fish'
      ? `适口饵排名 · ${ins.fishName || ins.fishKey}`
      : ins.view === 'bait'
        ? `饵效鱼情 · ${ins.baitName || ins.bait}`
        : '点位鱼情';
    // 标题栏是唯一拖拽把手；关闭按钮不触发拖动。
    const head = h('div', { class: 'zside-head', style: { gap: '8px', cursor: 'move', touchAction: 'none', userSelect: 'none' }, onpointerdown: startInspectDrag },
      h('b', { class: 'grow', text: title }),
      h('button', { type: 'button', class: 'btn ghost sm', title: '关闭鱼情浮框', 'aria-label': '关闭鱼情浮框', style: { padding: '0 8px' },
        onpointerdown: (e) => e.stopPropagation(), onclick: closeInspect }, svg(SVG.close, 15)));
    // 常驻信息：格子中心映射坐标 + 本格全部鱼的真实权重总和。
    const info = h('div', { class: 'row', style: { gap: '6px', flexWrap: 'wrap', padding: '6px 12px', borderBottom: '1px solid var(--line)' } },
      badge(inspectCellLabel()),
      badge(`总真实权重 ${fmtW(ins.presentWeight)}`),
      ins.view === 'fish' ? badge(`本鱼权重 ${fmtW(ins.pointWeight)}`) : null,
      badge(`世界 ${ins.hour} 时`));
    // 查询上下文：删掉鱼饵即可回到「本格全部鱼」。
    const ctxChildren = [];
    if (ins.view === 'bait') {
      ctxChildren.push(h('span', { class: 'muted small', text: '当前鱼饵：' }), badge(ins.baitName || ins.bait));
    } else if (ins.view === 'fish') {
      ctxChildren.push(h('span', { class: 'muted small', text: '当前鱼种：' }), badge(ins.fishName || ins.fishKey));
    } else {
      ctxChildren.push(h('span', { class: 'muted small', text: '未选鱼饵 / 鱼种：展示本格全部在场鱼' }));
    }
    if (ins.view !== 'cell') {
      ctxChildren.push(h('button', { type: 'button', class: 'btn ghost sm', title: '清除当前鱼饵/鱼种，恢复点位全部鱼', style: { padding: '0 8px', marginLeft: 'auto' }, onclick: () => {
        ins.view = 'cell'; ins.bait = ''; ins.baitName = ''; ins.fishKey = ''; ins.fishName = '';
        fetchInspectWeights();
      } }, '× 恢复点位鱼'));
    }
    const ctx = h('div', { class: 'row', style: { gap: '6px', alignItems: 'center', padding: '6px 12px', flexWrap: 'wrap', background: 'var(--surface-2)' } }, ...ctxChildren);

    // 浮框顶部：当前查询格的一昼夜鱼获预期。鱼种视角=这条鱼，鱼饵视角=这款饵。
    // 逐格独立计算，不列杂鱼；点热点格、非热点格、活动区外格会得到各自的数值。
    let expectCard = null;
    if (ins.view === 'fish' || ins.view === 'bait') {
      const isFish = ins.view === 'fish';
      const exp = ins.expect;
      if (!exp) {
        expectCard = h('div', { class: 'muted small', style: { padding: '8px 12px 0' },
          text: isFish ? '正在估算这条鱼在本格的一昼夜鱼获…' : '正在估算这款饵在本格的一昼夜鱼获…' });
      } else if (exp.ok) {
        const segLine = (label, seg) => h('div', { style: { flex: '1', minWidth: '126px' } },
          h('div', { class: 'muted small', text: `${label} ${seg.hours}h` }),
          h('div', { class: 'mono', text: `${n1(seg.target)} 条 · ${n1(seg.share_pct)}%` }));
        const targetName = isFish ? (exp.fish_name || exp.fish_key) : (exp.bait_name || exp.bait);
        const detail = isFish
          ? `本格${exp.cell_in_hotspot ? `在该鱼热点区（${exp.zone_cells} 格、实际倍率 ${exp.effective_boost}、零和因子 ×${exp.cell_factor}）` : '不在该鱼热点区'}；目标饵 ${exp.bait_name || exp.bait}`
          : `本格${exp.cell_in_hotspot ? `命中 ${exp.zone_cells} 条鱼的热点区` : '不在热点区'}；按好饵档等待节奏`;
        expectCard = h('div', { style: { margin: '8px 12px 0', padding: '8px 10px', borderRadius: '8px', background: 'var(--surface-2)', border: '1px solid var(--line)' } },
          h('div', { class: 'row', style: { justifyContent: 'space-between', alignItems: 'baseline', gap: '6px' } },
            h('b', { text: '一昼夜鱼获预期（本格）' }),
            h('span', { class: 'muted small', text: `${targetName} · ${exp.method} ${exp.rods}竿 · ${n1(exp.cycle_sec)}s/轮` })),
          h('div', { class: 'row', style: { gap: '8px', flexWrap: 'wrap', marginTop: '6px' } },
            segLine('白天', exp.day), segLine('夜间', exp.night),
            h('div', { style: { flex: '1', minWidth: '126px' } },
              h('div', { class: 'muted small', text: '全天合计' }),
              h('div', { class: 'mono', text: `${n1(exp.all.target)} / ${n1(exp.all.total)} 条 · ${n1(exp.all.share_pct)}%` }))),
          h('div', { class: 'muted', style: { fontSize: '11px', marginTop: '5px' },
            text: `按格 (${exp.cell[0]},${exp.cell[1]})：${detail}；无窝料，含溜鱼/换饵约 18 秒。${exp.note || ''}` }));
      }
    }

    const items = [];
    if (ins.loading) {
      items.push(callout('info', '正在计算鱼情…'));
    } else if (!ins.rows.length) {
      items.push(callout('warn', ins.view === 'fish' ? '这条鱼此刻在这个格子没有可吃的饵。' : ins.view === 'bait' ? '这个格子按当前鱼饵没有可刷出的鱼。' : '这个格子没有在场的鱼。'));
    } else if (ins.view === 'fish') {
      // 鱼种视角：这条鱼会吃的全部鱼饵，按好/中/差三档排名，附饵效参数。
      if (ins.pointWeight <= 0) items.push(callout('warn', '这条鱼此刻不在这个格子里（真实权重 0）；下面列的是它的常规适口饵，实际抽中比例为 0。'));
      for (let tier = 0; tier < 3; tier++) {
        const group = ins.rows.filter((r) => r.tier === tier);
        if (!group.length) continue;
        items.push(tierHead(tier, group.length, '款饵'));
        for (const row of group) {
          items.push(h('div', { class: 'list-item', style: { padding: '8px 10px', gap: '10px', alignItems: 'center', borderBottom: '1px solid var(--line)' } },
            h('div', { class: 'grow', style: { minWidth: 0 } },
              h('div', { class: 'small', text: `${row.name_zh || row.item_id} · ${row.category_name}${row.sub_label && row.sub_label !== '其他' ? '/' + row.sub_label : ''}` }),
              h('div', { class: 'muted', style: { fontSize: '11px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
                text: `${row.item_id} · 证据 T${row.evidence_tier} · 官服占比 ${Number(row.official_pct).toFixed(1)}% · 档位系数 ×${row.strength} · ${row.reason || ''}` })),
            h('div', { style: { textAlign: 'right', flex: 'none' } },
              h('div', { class: 'mono small', title: '来自「鱼饵偏好 → 鱼的习性（按类）」的食性数值，不是档位倍率',
                text: `饵强度 ${row.diet_strength !== undefined ? Number(row.diet_strength).toFixed(2) : '—'}${row.diet_label ? '（' + row.diet_label + '）' : ''}` }),
              h('div', { class: 'muted small', text: `权重 ${fmtW(row.weight)} · 抽中 ${Number(row.share).toFixed(1)}%` }))));
        }
      }
      if (ins.total > ins.rows.length) items.push(callout('info', `这条鱼共 ${ins.total} 款适口饵，浮框按好/中/差各取前 80 名。`));
    } else {
      // 点位鱼 / 鱼饵视角：按好/中/差/不吃/在场分组列鱼。
      const tierCount = ins.view === 'bait' ? 4 : 5;
      for (let tier = 0; tier < tierCount; tier++) {
        const group = ins.rows.filter((r) => r.tier === tier);
        if (!group.length) continue;
        items.push(tierHead(tier, group.length, '种鱼'));
        for (const row of group) {
          items.push(h('div', { class: 'list-item', style: { padding: '8px 10px', gap: '10px', alignItems: 'center', borderBottom: '1px solid var(--line)' } },
            h('div', { class: 'grow', style: { minWidth: 0 } },
              h('div', { class: 'small', text: `${row.fish_name || row.fish_key}${row.active ? ' · 热点区' : ''}` }),
              h('div', { class: 'muted', style: { fontSize: '11px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }, text: `${row.fish_key} · ${row.reason || ''}` })),
            h('div', { style: { textAlign: 'right', flex: 'none' } },
              h('div', { class: 'mono small', text: `真实权重 ${fmtW(row.weight)}` }),
              h('div', { class: 'muted small', text: `抽中 ${Number(row.share).toFixed(1)}%${row.base_weight !== undefined && Math.abs(Number(row.base_weight) - Number(row.weight)) > 1e-9 ? ` · 基础 ${fmtW(row.base_weight)}` : ''}` }))));
        }
      }
    }
    const list = h('div', { style: { overflow: 'auto', flex: '1', minHeight: 0, margin: '8px 12px' } }, ...items);
    let helpText;
    if (ins.view === 'fish') {
      helpText = `顶部一昼夜鱼获预期 = 这条鱼在本格用好饵、持续守竿的粗估：浮/底钓按 3 竿、路亚 1 竿，白天夜里分开，占比 = 本鱼预期条数 ÷ 用同款饵在本格钓到的全部鱼预期条数（不列杂鱼）。换格会按该格自己的权重/水深/热点重算：非热点格也可能有鱼，活动区外或不在场的鱼该格为 0。下面的适口饵排名按好/中/差三档；「饵强度」是「鱼饵偏好 → 鱼的习性（按类）」里的食性数值（拟饵/蠕虫/饵鱼/煮饵/植物/甲壳），不是倍率；档位系数 ×1＝规则允许或官服高频，×0.6＝玩家实测常用，×0.1＝同类白名单/保底，只用于算抽中比例 = 该饵对这条鱼的有效权重 ÷ 本格全部在场鱼权重 ${fmtW(ins.denom)}。`;
    } else if (ins.view === 'bait') {
      helpText = `顶部一昼夜鱼获预期 = 用这款饵在本格、持续守竿的粗估：浮/底钓按 3 竿、路亚 1 竿，白天夜里分开，占比 = 这款饵钓获 ÷ 本格满配钓获（每条鱼各用自己最适口饵的上限），不列杂鱼。换格会按该格自己的权重/水深/热点重算。分母 ${fmtW(ins.denom)} = 本格全部在场鱼真实权重 ${fmtW(ins.presentWeight)}，吃这款饵的有效权重 ${fmtW(ins.totalWeight)}。`;
    } else {
      helpText = `权重已按此刻天气/温度/昼夜修正；分母 ${fmtW(ins.denom)} = 本格全部在场鱼真实权重 ${fmtW(ins.presentWeight)}${ins.denomFloor > 0 ? `，下限 ${fmtW(ins.denomFloor)}` : '（下限开关关闭）'}。未选饵时展示本格所有在场的鱼，鱼都在场，吃饵的鱼要从其它鱼的缝隙里挤过去。${ins.rows.some((r) => r.active) ? ' 带「热点区」标记的鱼已按零和折算：倍率受「非热点格权重不低于 1」上限截断，所以热点格权重会出现两位小数，非热点格最低仍保留 ≥1。' : ''}`;
    }
    const help = h('div', { class: 'help', style: { padding: '0 12px 10px' }, text: helpText });
    inspectBox.replaceChildren(...[head, info, ctx, expectCard, list, help].filter(Boolean));
  }
  // 用鼠标箭头 / 鱼情工具点格，或从右侧拖饵到地图格：打开同一个浮框。
  async function queryCell(gx, gz, baitOverride) {
    if (S.water.size > 0 && !S.water.has(cellKey(gx, gz))) { toast('这个格子不在绘制的水域内，请在涂过水域的格子上查询', 'bad'); return; }
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; await flushAutoSave(); }
    const ins = S.inspect;
    ins.gx = gx; ins.gz = gz; ins.open = true; ins.rows = [];
    ins.cat = S.baitPage.cat; ins.sub = S.baitPage.sub;
    if (baitOverride) {
      ins.view = 'bait'; ins.bait = baitOverride.item_id; ins.baitName = baitOverride.name_zh || baitOverride.item_id;
    } else if (S.rightTab === 'bait' && S.baitPage.selected) {
      const b = S.baitPage.selected;
      ins.view = 'bait'; ins.bait = b.item_id; ins.baitName = b.name_zh || b.item_id;
    } else if (S.rightTab === 'fish' && S.active) {
      ins.view = 'fish'; ins.fishKey = S.active; ins.fishName = fishName.get(S.active) || S.active;
    } else {
      ins.view = 'cell'; ins.bait = ''; ins.baitName = ''; ins.fishKey = ''; ins.fishName = '';
    }
    inspectBox.style.display = 'flex';
    inspectBox.style.flexDirection = 'column';
    renderInspect();
    await fetchInspectWeights();
  }
  function closeInspect() {
    S.inspect.open = false;
    inspectBox.style.display = 'none';
  }

  // ---------- 右侧面板 ----------
  const side = h('div', { class: 'card zmap-side' });
  let statsEl;
  let drawWaterPanel = () => {};
  function updateSideStats() {
    if (!statsEl) return;
    const n = S.cfg.size;
    const cells = [...S.cfg.values()].reduce((a, c) => a + (c.mode === 'area' ? c.cells.size : 0), 0);
    const zones = [...S.cfg.values()].reduce((a, c) => a + (c.zoneCells ? c.zoneCells.size : 0), 0);
    statsEl.textContent = `${n} 条鱼 · 活动 ${cells} 格 · 热点 ${zones} 格 · 水域 ${S.water.size} 格`;
  }
  async function loadWater() {
    try {
      const d = await api('/api/fish/water?loc=' + encodeURIComponent(loc));
      S.water.clear();
      for (const c of (d.rows || [])) S.water.set(cellKey(c.gx, c.gz), { kind: c.kind, depth: c.depth });
    } catch (e) { /* 未涂水域按全图兜底 */ }
    S.waterDirty = false;
    drawWater(); updateSideStats(); drawWaterPanel();
  }
  async function saveWater() {
    const cells = [...S.water.entries()].map(([ck, v]) => { const [gx, gz] = splitCK(ck); return { gx, gz, kind: v.kind, depth: v.depth }; });
    try {
      const res = await post('/api/fish/water', { loc, cells });
      S.waterDirty = false;
      drawWaterPanel();
      // 水域更新后后端会裁剪全域鱼落在水外的热点格，需要重新读回配置。
      const trimmed = Number(res.trim_cells) || 0;
      if (trimmed > 0) await reload();
      drawActive(); refreshProps && refreshProps(); updateSideStats();
      refreshInspectIfOpen();
      toast(`已保存 ${res.cells ?? cells.length} 格水域${trimmed ? `；裁剪了 ${trimmed} 个水外热点格` : ''}`);
    } catch (e) { toast(errText(e), 'bad'); }
  }
  function renderSide() {
    const list = h('div', { class: 'list', style: { maxHeight: '340px', overflow: 'auto' } });
    const drawList = () => {
      const q = S.filter.trim().toLowerCase();
      const groups = [...new Set([...S.cfg.values()].map((c) => ((c.group || '') + '').trim()).filter(Boolean))].sort();
      const applyGroup = (key, name) => {
        let cfg = S.cfg.get(key);
        if (!cfg) { cfg = freshCfg(key); S.cfg.set(key, cfg); }
        const oldGroup = cfg.group;
        cfg.group = name; cfg.touched = true;
        // 加入已有分组：自动继承组内已有鱼的分布格/热点格/证据点位/模式，
        // 让新组员立刻套用组内数据。拆组（name 为空）时什么都不清，只清组归属。
        if (name && name !== oldGroup) {
          const source = fishInGroup(name).map((k) => S.cfg.get(k)).find((c) => c && c.touched &&
            (c.cells.size || c.zoneCells.size || c.points.size));
          if (source && source !== cfg) {
            cfg.mode = source.mode; cfg.weight = source.weight; cfg.color = source.color;
            cfg.zoneEnabled = source.zoneEnabled;
            cfg.cells = new Map(source.cells); cfg.zoneCells = new Set(source.zoneCells);
            cfg.points = new Set(source.points);
          }
        }
        // 同组已有配置一并标脏，保证保存时整组都带上分组字段。
        for (const k of fishInGroup(name)) {
          const peer = S.cfg.get(k);
          if (peer) peer.touched = true;
        }
        markDirty(); drawList(); drawActive(); drawProps(); updateSideStats();
        toast(name ? `已加入分组「${name}」：同组鱼共用涂色格与热点格，新组员已自动套用组内数据` : '已移出分组（仅清组归属，本鱼已有数据保留；已自动保存）');
      };
      const rows = (roster || []).filter((f) => !q || `${f.fish_key} ${f.name_zh}`.toLowerCase().includes(q));
      list.replaceChildren(...rows.map((f) => {
        const key = f.fish_key;
        const cfg = S.cfg.get(key);
        const on = S.sel.has(key);
        const g = groupOf(key);
        const sw = h('span', { style: { width: '12px', height: '12px', borderRadius: '3px', background: cfg ? cfg.color : autoColor(key), display: 'inline-block', flex: 'none' } });
        const groupSel = h('select', {
          class: 'select', title: '分组：同组鱼视为同一科，共用涂色格与热点格；拆组只清归属不清数据',
          style: { width: '84px', fontSize: '11px', padding: '2px 4px', flex: 'none' },
          onclick: (e) => e.stopPropagation(),
          onchange: (e) => {
            const v = e.target.value;
            if (v !== '__new') { applyGroup(key, v); return; }
            const input = h('input', { class: 'input', placeholder: '输入分组名（例如 鲤科）' });
            dialog({ title: '新建鱼分组', desc: '同组鱼共用涂色格与热点格；拆组只清归属、不清本鱼数据，新组员自动套用组内数据。', body: input, actions: [
              { label: '取消', kind: 'ghost' },
              { label: '创建', kind: 'primary', onClick: () => {
                const name = (input.value || '').trim();
                if (!name) return true;
                applyGroup(key, name);
              } },
            ] });
          },
        },
          h('option', { value: '', text: '无分组', selected: !g }),
          ...groups.map((name) => h('option', { value: name, text: name, selected: g === name })),
          h('option', { value: '__new', text: '＋新建分组' }));
        return h('div', {
          class: 'list-item clickable' + (on ? ' on' : ''), style: { padding: '6px 9px', gap: '8px' },
          onclick: () => toggleFish(key),
        }, sw, groupSel,
          h('div', { class: 'grow', style: { minWidth: 0 } },
            h('div', { class: 'small', style: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }, text: f.name_zh || key }),
            cfg ? h('div', { class: 'muted', style: { fontSize: '11px' }, text: `${MODE_NAME[cfg.mode]} · w${cfg.weight}${cfg.mode === 'area' ? ' · ' + cfg.cells.size + '格' : ''}${g ? ' · ' + fishInGroup(g).length + '鱼共组' : ''}` }) : h('div', { class: 'muted', style: { fontSize: '11px' }, text: '未配置' })),
          h('span', { class: 'muted small', text: on ? '✓' : '' }));
      }));
    };
    const search = h('input', { class: 'input', placeholder: '筛选鱼种', oninput: (e) => { S.filter = e.target.value; drawList(); } });

    // 鱼饵页：筛选出的饵可拖到地图格，或点选后用鼠标箭头点格子查询。
    const baitList = h('div', { class: 'list', style: { maxHeight: 'calc(100vh - 380px)', overflow: 'auto' } });
    let baitFilterEls = null;
    function drawBaitList() {
      const bp = S.baitPage;
      const cat = bp.categories.find((c) => c.key === bp.cat);
      const catSel = h('select', { class: 'select', style: { minWidth: '112px' }, onchange: async (e) => {
        bp.cat = Number(e.target.value) || 0; bp.sub = 0;
        try { await loadBaitItems(); } catch (err) { toast(errText(err), 'bad'); }
      } },
        h('option', { value: '0', text: '全部大类', selected: !bp.cat }),
        ...bp.categories.map((c) => h('option', { value: String(c.key), text: `${c.label}（${c.count}）`, selected: bp.cat === c.key })));
      const subSel = h('select', { class: 'select', style: { minWidth: '132px' }, onchange: async (e) => {
        bp.sub = Number(e.target.value) || 0;
        try { await loadBaitItems(); } catch (err) { toast(errText(err), 'bad'); }
      } },
        h('option', { value: '0', text: '全部系列', selected: !bp.sub }),
        ...((cat && cat.children) || []).map((s) => h('option', { value: String(s.sub), text: `${s.label}（${s.count}）`, selected: bp.sub === s.sub })));
      const qInput = h('input', { class: 'input', placeholder: '搜索饵名 / item_id', value: bp.q, style: { width: '100%' }, onchange: async (e) => {
        bp.q = e.target.value.trim();
        try { await loadBaitItems(); } catch (err) { toast(errText(err), 'bad'); }
      } });
      baitFilterEls.replaceChildren(
        h('div', { class: 'row', style: { gap: '8px', flexWrap: 'wrap', alignItems: 'center' } }, catSel, subSel),
        qInput);
      const rows = bp.items.slice(0, 200).map((b) => {
        const on = bp.selected && bp.selected.item_id === b.item_id;
        return h('div', {
          class: 'list-item clickable' + (on ? ' on' : ''), draggable: 'true',
          title: '拖到地图格子直接查鱼情；或点选后用左侧鼠标箭头点格子',
          style: { padding: '6px 9px', gap: '8px', alignItems: 'center', cursor: 'grab' },
          onclick: () => {
            bp.selected = on ? null : b;
            drawBaitList();
            toast(on ? '已取消选饵' : `已选中鱼饵：${b.name_zh || b.item_id}，点地图格子或拖到格子上查询`);
          },
          ondragstart: (e) => {
            e.dataTransfer.setData(DRAG_BAIT, JSON.stringify({ item_id: b.item_id, name_zh: b.name_zh || b.item_id }));
            e.dataTransfer.effectAllowed = 'copy';
            bp.selected = b;
            drawBaitList();
          },
        },
          h('span', { style: { width: '10px', height: '10px', borderRadius: '3px', background: b.category === 17 ? '#4d96ff' : '#ff9f43', display: 'inline-block', flex: 'none' } }),
          h('div', { class: 'grow', style: { minWidth: 0 } },
            h('div', { class: 'small', style: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }, text: b.name_zh || b.item_id }),
            h('div', { class: 'muted', style: { fontSize: '11px' }, text: `${b.category_name || (b.category === 17 ? '拟饵' : '饵料')} · ${b.sub_label || ''}${on ? ' · 已选中' : ''}` })),
          h('span', { class: 'muted small', text: on ? '✓' : '⠿' }));
      });
      if (bp.loading) rows.unshift(h('div', { class: 'muted small', style: { padding: '8px' }, text: '正在加载鱼饵目录…' }));
      else if (!rows.length) rows.push(h('div', { class: 'muted small', style: { padding: '8px' }, text: '没有匹配的鱼饵，试试改大类/系列或搜索关键字。' }));
      if (bp.items.length > 200) rows.push(h('div', { class: 'muted small', style: { padding: '8px' }, text: `只显示前 200 条（共 ${bp.items.length} 条），可继续用上面的筛选缩小范围。` }));
      baitList.replaceChildren(...rows);
    }
    async function loadBaitItems() {
      const bp = S.baitPage;
      const q = new URLSearchParams({ limit: '500' });
      if (bp.cat) q.set('cat', String(bp.cat));
      if (bp.sub) q.set('sub', String(bp.sub));
      if (bp.q) q.set('q', bp.q);
      bp.loading = true; drawBaitList();
      try {
        const d = await api('/api/bait/items?' + q.toString());
        bp.items = d.rows || [];
      } catch (e) { toast(errText(e), 'bad'); bp.items = []; }
      bp.loading = false; drawBaitList();
    }
    baitFilterEls = h('div', { class: 'zsec', style: { gap: '8px' } }, h('div', { class: 'zsec-title', text: '鱼饵筛选' }));
    drawBaitList();
    ensureInspectCatalog().then(drawBaitList).catch(() => {});
    const baitPane = h('div', { class: 'zside-body', style: { display: S.rightTab === 'bait' ? '' : 'none' } },
      h('div', { class: 'help', text: '筛出鱼饵后可以①直接把条目拖到地图上的有效水域格，②点选条目后用左侧鼠标箭头点格子。两种操作都会打开同一个鱼情浮框，显示这款饵在该格对应的鱼种、真实权重与抽中比例；也可以把饵条目拖到已打开的浮框里直接刷新。' }),
      baitFilterEls,
      h('div', { class: 'card' }, baitList));

    // 水域属性：只在「水域画笔」页显示；画笔大小在左侧工具栏，与鱼群共用。
    const waterPanel = h('div', { class: 'zsec' });
    drawWaterPanel = () => {
      const seg = segmented(WATER.map((w) => [w.key, w.label]), S.waterKind, (v) => { S.waterKind = v; drawWaterPanel(); });
      const depthVal = h('span', { class: 'muted small', text: `水深 ${S.waterDepth} m（alpha ${S.waterDepth}）` });
      const depth = h('input', { type: 'range', min: '1', max: '255', value: String(S.waterDepth), style: { width: '100%' }, oninput: (e) => {
        S.waterDepth = Number(e.target.value);
        depthVal.textContent = `水深 ${S.waterDepth} m（alpha ${S.waterDepth}）`;
      } });
      waterPanel.replaceChildren(
        h('div', { class: 'zsec-title' }, '水域属性', h('span', { class: 'muted small', style: { marginLeft: '8px' }, text: `${S.water.size} 格${S.waterDirty ? ' · 未保存' : ''}` })),
        h('div', { class: 'help', text: '用左侧画笔在地图上涂水面；绿色=流动河水、蓝色=海水、棕色=单独池塘、黄色=不流动的断头河。水域是鱼群落点的范围：全域鱼热点只能涂在水域格内，水域更新会自动裁掉落在水外的热点。没涂水域的地图视为全图水域。画笔大小在左侧工具栏下方，与鱼群画笔共用。' }),
        h('div', { class: 'field' }, h('label', {}, '水域类型'), seg),
        h('div', { class: 'field' }, h('label', {}, '水深（1 单位 = 1 米，对应 alpha 0–255）'), depth, depthVal));
    };

    // 当前选中鱼的属性面板
    const props = h('div', { class: 'zsec' });
    const drawProps = () => {
      if (!S.active) { props.replaceChildren(h('div', { class: 'muted small', text: '选中一条或多条鱼后可设置分布模式、基础权重、热点倍率与颜色（只作用于最后选中的鱼）；在地图上涂色会同步写到所有选中的鱼，并自动切到区域模式。' })); return; }
      const key = S.active;
      let cfg = S.cfg.get(key);
      if (!cfg) { cfg = freshCfg(key); S.cfg.set(key, cfg); }
      const modeSeg = segmented([['global', '全域'], ['deep', '深水'], ['area', '区域']], cfg.mode, (v) => {
        cfg.mode = v;
        // 切模式后原热点格可能不再合法（区域鱼热点须在活动区内）：切到区域时
        // 裁掉活动区外的热点；全域/深水时热点须在水域内，水域为空则全图皆水域。
        if (v === 'area' && cfg.zoneCells.size) {
          for (const ck of [...cfg.zoneCells]) if (!cfg.cells.has(ck)) cfg.zoneCells.delete(ck);
        }
        cfg.touched = true; markDirty(); drawProps(); drawPaint(); drawActive();
      });
      // 基础权重 × 生效倍率 = 热点权重（只读）；生效倍率会被「冷格 ≥1」上限截断。
      const hotWeightInput = h('input', { class: 'input num', readonly: true, tabindex: -1, value: String(cfg.weight) });
      // 零和有两条上限：①热点不得拿走超过整块活动区；②非热点格折算后不得低于 1。
      // 后者优先，宁可截低实际倍率也不让这条鱼在某格绝迹。
      const clampHelp = h('div', { class: 'help', style: { marginTop: '6px' }, text: '' });
      const clampInfo = () => hotspotFloorInfo(cfg, cfg.zoneCells, Math.max(1, Number(boostInput.value) || 1));
      const refreshHotWeight = () => {
        const base = clampW(Number(baseInput.value));
        const info = clampInfo();
        // 有热点格时显示真正生效的热点权重；没有热点格时按「基础权重×设定倍率」预览。
        hotWeightInput.value = String(info && Number.isFinite(info.cap) ? info.hotWeight : r2n(base * Math.max(1, Number(boostInput.value) || 1)));
        clampHelp.textContent = !info || !Number.isFinite(info.cap) ? ''
          : info.eff >= info.set - 1e-9
            ? `生效倍率 ${info.eff}（上限 ${info.cap}）：热点格实际权重 ${info.hotWeight}，非热点格最低权重 ${info.coldWeight}（≥1）。改基础权重会同步刷新两档权重。`
            : `⚠ 最低权重上限 ${info.cap}：设定 ${info.set} 倍会截到 ${info.eff} 倍；热点格实际 ${info.hotWeight}（${info.sampleHot}×${info.eff}，小数由此而来），非热点格最低 ${info.coldWeight}。要让 ${info.set} 倍完整生效，请减少热点格或扩大活动区。`;
      };
      const baseInput = h('input', { class: 'input num', type: 'number', min: '1', max: String(W_MAX), step: '1', value: String(cfg.weight),
        oninput: refreshHotWeight, onchange: (e) => {
          const v = clampW(e.target.value);
          e.target.value = String(v);
          cfg.weight = v; cfg.touched = true; markDirty();
          // 区域模式真正生效的是格权重：改默认权重时同步已有格，避免看起来改了实际未生效。
          if (cfg.mode === 'area') for (const ck of cfg.cells.keys()) cfg.cells.set(ck, v);
          refreshHotWeight();
          if (cfg.mode === 'area') { drawPaint(); updateSideStats(); }
          drawActive();
        } });
      const deepInput = h('input', { class: 'input num', value: String(cfg.deep_min_m), onchange: (e) => {
        cfg.deep_min_m = Math.max(0, Number(e.target.value) || 8);
        for (const ck of [...cfg.zoneCells]) if (!hotspotCellAllowed(cfg, ck)) cfg.zoneCells.delete(ck);
        cfg.touched = true; markDirty(); drawActive(); refreshProps();
      } });
      const colorRow = h('div', { class: 'row', style: { gap: '6px', flexWrap: 'wrap' } },
        ...PALETTE.map((c, i) => h('button', {
          type: 'button', title: PALETTE_LABEL[i], 'aria-label': '颜色 ' + PALETTE_LABEL[i],
          style: { width: '22px', height: '22px', borderRadius: '5px', border: cfg.color.toLowerCase() === c.toLowerCase() ? '2px solid #fff' : '1px solid var(--line)', background: c, cursor: 'pointer' },
          onclick: () => { cfg.color = c; cfg.touched = true; markDirty(); drawProps(); drawPaint(); drawActive(); drawList(); },
        })));
      const zoneCount = cfg.zoneCells ? cfg.zoneCells.size : 0;
      const zoneToggle = h('input', { type: 'checkbox', checked: cfg.zoneEnabled !== false, onchange: (e) => setZoneEnabled(key, e.target.checked) });
      // 热点倍率真源是 fish_active_boost（默认分档 3/6/12，手改保留分档）。
      const boostInput = h('input', { class: 'input num', type: 'number', min: '1', step: '0.1', value: '1',
        oninput: refreshHotWeight, onchange: (e) => {
          const v = Math.round(Math.max(1, Number(e.target.value) || 1) * 100) / 100;
          saveBoost(key, v).then((applied) => {
            if (applied != null) e.target.value = String(applied);
            refreshHotWeight();
          });
        } });
      // 无热点区时默认倍率显示 1；一旦涂了热点格就回读真源显示真实分档（普通鱼 12）。
      // 手改过的值（source 不是默认导入前缀）始终照常显示、照常参与计算。
      const syncBoostValue = () => {
        api('/api/fish/paint/boost?loc=' + encodeURIComponent(loc) + '&fish_key=' + encodeURIComponent(key))
          .then((d) => {
            let m = Number(d && d.boost);
            const src = String((d && d.source) || '');
            if (!Number.isFinite(m) || m <= 0) m = 1;
            S.boosts[key] = { boost: m, source: src };
            if (cfg.zoneCells.size === 0 && src.startsWith(AUTO_BOOST_SOURCE)) m = 1;
            boostInput.value = String(Math.round(m * 100) / 100);
            refreshHotWeight();
          })
          .catch(() => { boostInput.value = '1'; refreshHotWeight(); });
      };
      syncBoostValue();
      refreshHotWeight();
      // 证据点位列表：这条鱼自身的视觉标记，单鱼独立，不与同科共享。
      const pointSorted = [...(cfg.points || [])].sort((a, b) => {
        const [ax, az] = splitCK(a), [bx, bz] = splitCK(b);
        return ax - bx || az - bz;
      });
      const removePoint = (ck) => {
        if (cfg.points.delete(ck)) {
          if (S.hoverPoint === ck) S.hoverPoint = null;
          cfg.touched = true; markDirty(); drawActive(); drawTop(); refreshProps(); updateSideStats();
          toast('已删除 1 个证据点位，已自动保存');
        }
      };
      const pointRows = pointSorted.length
        ? pointSorted.map((ck) => {
          const [gx, gz] = splitCK(ck);
          const row = h('div', { class: 'row', style: { justifyContent: 'space-between', gap: '8px', padding: '3px 0', borderTop: '1px solid var(--line)', cursor: 'default' },
            onmouseenter: () => { S.hoverPoint = ck; row.style.background = 'var(--accent-soft)'; drawTop(); },
            onmouseleave: () => { if (S.hoverPoint === ck) S.hoverPoint = null; row.style.background = ''; drawTop(); } },
            h('span', { class: 'mono small', text: `格 (${gx}, ${gz})` }),
            h('button', { type: 'button', class: 'btn ghost sm', title: '删除这个点位', 'aria-label': '删除点位 ' + ck, style: { padding: '0 8px', color: '#f08a97' }, onclick: () => removePoint(ck) }, '×'));
          return row;
        })
        : [h('div', { class: 'muted small', text: '暂无证据点位（用左侧「证据点位」工具在地图上标注，白心黑环，纯视觉）' })];
      const pointDropdown = h('details', { class: 'advanced', style: { marginTop: '8px' }, open: S.pointListOpen || null,
        ontoggle: (e) => { S.pointListOpen = e.currentTarget.open; if (!e.currentTarget.open && S.hoverPoint) { S.hoverPoint = null; drawTop(); } } },
        h('summary', {}, `证据点位列表 `, h('small', { text: `（${pointSorted.length} 个；悬停定位地图，点 X 删除）` })),
        h('div', { style: { paddingTop: '6px' } }, ...pointRows));
      props.replaceChildren(
        h('div', { class: 'zsec-title', text: fishName.get(key) || key }),
        h('div', { class: 'muted small', style: { marginBottom: '8px' }, text: `已选中 ${S.sel.size} 条鱼 · 属性只改当前鱼；涂色会同步写到所有选中的鱼（活动区涂色自动切到区域模式）` }),
        h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: '分布模式' }), modeSeg,
          h('div', { class: 'help', text: cfg.mode === 'global' ? '全域：全图按该权重均匀出这条鱼。' : cfg.mode === 'deep' ? '深水：落点水深达阈值才出（水深为服务端模拟值）。' : '区域：只在图上涂过的活动区格按格权重出鱼。' })),
        cfg.mode === 'deep' ? h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: '水深阈值（米）' }), deepInput,
          h('div', { class: 'help', text: '落点水深 ≥ 此值才出这条鱼。' })) : null,
        h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: `基础权重（≤${W_MAX}） × 生效倍率 = 热点权重（只读）` }),
          h('div', { class: 'row', style: { gap: '6px', alignItems: 'flex-end', flexWrap: 'wrap' } },
            h('div', { style: { width: '76px' } }, h('div', { class: 'muted small', text: '基础权重' }), baseInput),
            h('span', { class: 'mono', style: { paddingBottom: '6px' }, text: '×' }),
            h('div', { style: { width: '76px' } }, h('div', { class: 'muted small', text: '热点倍率' }), boostInput),
            h('span', { class: 'mono', style: { paddingBottom: '6px' }, text: '=' }),
            h('div', { style: { width: '92px' } }, h('div', { class: 'muted small', text: '热点权重（只读）' }), hotWeightInput),
          ),
          h('div', { class: 'help', text: `基础权重决定这条鱼在格子里的数量（1–${W_MAX}，只有它有上限）；热点倍率没有固定上限，但已有热点区时会被动态封顶：必须保证非热点格折算后权重不低于 1。热点权重 = 基础权重 × 生效倍率，是只读计算值、只用于手涂热点格的零和聚团。改基础权重会同步刷新热点格与非热点格的实际权重。没有热点区时倍率按 1 显示；涂了热点格会自动回读真实分档（普通鱼 12），手改过的倍率会保留。` }),
          clampHelp,
        ),
        h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: '涂色' }), colorRow),
        h('div', { class: 'field' }, h('label', { text: '热点区（手涂聚团）' }),
          h('div', { class: 'row', style: { gap: '8px', alignItems: 'center', marginBottom: '6px' } }, zoneToggle, h('span', { class: 'muted small', text: cfg.zoneEnabled !== false ? '已启用热点区' : '已关闭热点区' })),
          h('div', { class: 'help', text: `当前已涂 ${zoneCount} 个热点格；用左侧「热点区画笔」在地图上涂/擦（涂格即自动启用热点区）。聚团是零和的：热点格按生效倍率升高、其余格等比例压低，这条鱼在水域里的总数不变。硬约束：任何鱼在自己活动区的非热点格权重不得低于 1——继续涂热点或把倍率调过高都会被拦下并提示；因此热点格实际权重可能是两位小数。环境只改咬钩意愿不改位置。默认倍率按稀有度分档（极其罕见×3、罕见×6、普通×12），上方第二个输入框可手改（改高会被自动截到上限）。` }),
          pointDropdown,
        ),
      );
    };

    // 生态化热点区全局参数：只保留总开关、兜底倍率与分母下限开关。
    // suppress/inhibit/activation/自动重掷已在生态化发鱼里废弃，不再暴露。
    const zoneSec = h('div', { class: 'zsec' });
    let zoneTunables = {};
    let zoneTunablesLoaded = false;
    let zoneTunablesError = false;
    let loadZoneTunables;
    const setZoneTunable = async (key, value) => {
      try {
        await post('/api/tunables', { key, value: String(value) });
        zoneTunables[key] = String(value);
        refreshInspectIfOpen();
        toast('已生效；判鱼侧约 30 秒内同步');
      } catch (e) {
        toast(errText(e), 'bad');
        drawZoneSec();
      }
    };
    const drawZoneSec = () => {
      if (!zoneTunablesLoaded) {
        zoneSec.replaceChildren(
          h('div', { class: 'zsec-title' }, '热点区（生态聚团）'),
          h('div', { class: 'help', text: zoneTunablesError ? '运行参数读取失败，不能安全显示或修改生态开关。' : '正在读取运行参数…' }),
          zoneTunablesError ? btn('重试', () => loadZoneTunables(), 'sm') : null);
        return;
      }
      const on = (key, def) => String(zoneTunables[key] ?? def) === '1';
      const numRow = (key, label, min, max, step, def) => h('div', { class: 'field' },
        h('label', { class: 'muted small', text: label }),
        h('input', { class: 'input num', type: 'number', min: String(min), max: String(max), step: String(step), value: String(zoneTunables[key] ?? def ?? ''), onchange: async (e) => {
          const cur = Number(zoneTunables[key] ?? def ?? 0);
          const v = Math.min(max, Math.max(min, Number(e.target.value) || cur));
          e.target.value = String(v);
          await setZoneTunable(key, v);
        } }));
      zoneSec.replaceChildren(
        h('div', { class: 'zsec-title' }, '热点区（生态聚团）'),
        h('div', { class: 'help', text: '生态化发鱼分两层：①零和恒定控制——基础权重经手涂热点、窝料各做一次零和搬运，总权重（抽象鱼数）守恒；②实际鱼权重——拿零和结果叠钓点、天气、水温、昼夜、拟饵等，得到落饵点真实在场的鱼，再按食性分档抽吃饵鱼。环境只改咬钩意愿，不参与第一层、不改鱼的位置；热点唯一来源是画笔手涂格，无自动选块/重掷。' }),
        h('div', { class: 'field' }, h('label', { class: 'muted small' },
          h('input', { type: 'checkbox', checked: on('bait_first_roll_enabled', 0), onchange: (e) => setZoneTunable('bait_first_roll_enabled', e.target.checked ? '1' : '0') }), ' 启用饵优先发鱼链（默认关闭）')),
        h('div', { class: 'field' }, h('label', { class: 'muted small' },
          h('input', { type: 'checkbox', checked: on('fish_active_zone_enabled', 0), onchange: (e) => setZoneTunable('fish_active_zone_enabled', e.target.checked ? '1' : '0') }), ' 启用热点区聚团')),
        numRow('fish_active_zone_boost', '兜底热点倍率（查不到分档时用，默认 12；倍率不设上限）', 1, 1000000, 0.1, 12),
        h('div', { class: 'field', style: { marginTop: '8px' } }, h('label', { class: 'muted small' },
          h('input', { type: 'checkbox', checked: on('bait_first_denom_floor_enabled', 0), onchange: (e) => setZoneTunable('bait_first_denom_floor_enabled', e.target.checked ? '1' : '0') }), ' 启用总权重下限（默认关闭）')),
        numRow('bait_first_denom_floor', '总权重下限（默认 124，需先开启开关）', 1, 100000, 1, 124),
        h('div', { class: 'help', text: '饵优先发鱼链默认关闭，确认迁移、区域名册和鱼口门都符合预期后再开启。默认热点倍率按 (水域,鱼种) 权重稀有度分档：1–5 极其罕见×3、6–12 罕见×6、13+ 普通×12；查不到时按兜底值，单鱼可在上方属性栏手改且分档标签不变。已有热点区时倍率动态封顶，保证非热点格权重不低于 1，判鱼折算也按同一口径截断。区域鱼热点须至少留 1 格活动区在热点之外；全域鱼热点落在已涂水域内（水域更新会裁掉水外热点）。概率分母是落饵点全部在场鱼的权重和（含不吃这款饵的鱼），分子才是吃饵鱼份额；总权重下限默认关闭，开启后分母不足下限时按下限算，模拟鱼少区域鱼口下降。' }));
    };
    refreshZoneSec = drawZoneSec;
    loadZoneTunables = () => {
      zoneTunablesError = false;
      drawZoneSec();
      api('/api/tunables').then((t) => {
        zoneTunables = t || {};
        zoneTunablesLoaded = true;
        drawZoneSec();
      }).catch(() => {
        zoneTunablesError = true;
        drawZoneSec();
      });
    };
    loadZoneTunables();

    function toggleFish(key) {
      if (S.sel.has(key)) { S.sel.delete(key); if (S.active === key) S.active = S.sel.size ? [...S.sel][S.sel.size - 1] : null; }
      else { S.sel.add(key); S.active = key; }
      if (S.hoverPoint) { S.hoverPoint = null; drawTop(); }
      drawList(); drawProps(); drawPaint(); drawActive();
      updateSideStats();
    }

    refreshProps = drawProps;
    refreshList = drawList;
    statsEl = h('span', { class: 'muted small' });
    updateSideStats();
    drawList(); drawProps(); drawZoneSec(); drawWaterPanel();

    const resetBtn = btn('清空此图', async () => {
      const ok = await confirmClear();
      if (!ok) return;
      try {
        await post('/api/fish/paint/clear', { loc });
        S.cfg.clear(); S.dirty = false; renderSide(); drawPaint(); updateSideStats();
        refreshInspectIfOpen();
        toast('已清空此图的画笔配置');
      } catch (e) { toast(errText(e), 'bad'); }
    }, 'danger sm', { icon: 'trash' });
    const syncBtn = btn('同步默认权重', () => {
      let fishes = 0, cells = 0;
      for (const cfg of S.cfg.values()) {
        if (cfg.mode !== 'area' || !cfg.cells.size) continue;
        let changed = false;
        const w = clampW(cfg.weight);
        for (const ck of cfg.cells.keys()) {
          if (cfg.cells.get(ck) !== w) { cfg.cells.set(ck, w); cells++; changed = true; }
        }
        if (changed) { cfg.touched = true; fishes++; }
      }
      if (!fishes) { toast('没有需要同步的区域格子', 'bad'); return; }
      markDirty(); drawPaint(); updateSideStats();
      toast(`已把 ${fishes} 条鱼的 ${cells} 格改为各自默认权重，正在自动保存`);
    }, 'sm', { title: '修复旧数据：此前多选涂色曾把所有鱼统一写成 30，点此按每条鱼属性里的默认权重重设已涂格' });
    const hotBtn = btn('按渔获点预标活动区', async () => {
      const keys = S.sel.size ? [...S.sel] : (S.active ? [S.active] : []);
      if (!keys.length) { toast('先在左侧鱼列表里选中鱼', 'bad'); return; }
      const ok = await new Promise((resolve) => {
        dialog({ title: '按历史渔获点预标活动区？', desc: '把选中鱼的历史渔获点位预标成活动区格（不是热点格）：次数 ≥8 标 3×3，其余标单格；合并进已有涂色，不删除已有格子。预标后自动写入，可再手动微调。', actions: [
          { label: '取消', kind: 'ghost', onClick: () => resolve(false) },
          { label: '预标', kind: 'primary', onClick: () => resolve(true) },
        ], onClose: () => resolve(false) });
      });
      if (!ok) return;
      try {
        const data = await api('/api/fish/hotspots?loc=' + encodeURIComponent(loc));
        let fishes = 0, cells = 0;
        for (const row of (data.rows || [])) {
          if (!keys.includes(row.fish_key)) continue;
          let cfg = S.cfg.get(row.fish_key);
          if (!cfg) { cfg = freshCfg(row.fish_key); S.cfg.set(row.fish_key, cfg); }
          if (cfg.mode !== 'area') cfg.mode = 'area';
          const w = clampW(cfg.weight);
          let changed = false;
          for (const sp of (row.spots || [])) {
            for (const ck of hotspotCells(sp.spot, sp.catches)) {
              if (cfg.cells.get(ck) !== w) { cfg.cells.set(ck, w); cells++; changed = true; }
            }
          }
          if (changed) { cfg.touched = true; fishes++; }
        }
        if (!fishes) { toast('选中的鱼没有历史渔获点数据', 'bad'); return; }
        markDirty(); drawPaint(); if (refreshProps) refreshProps(); updateSideStats();
        toast(`已为 ${fishes} 条鱼预标 ${cells} 格活动区，正在自动保存`);
      } catch (e) { toast(errText(e), 'bad'); }
    }, 'sm', { title: '用服务端历史渔获点位给选中的鱼预标活动区格（非热点格），改动会自动写入' });
    const saveBtn = btn('保存', saveAll, 'primary');
    const clearWaterBtn = btn('清除水域', async () => {
      const ok = await new Promise((resolve) => dialog({ title: '清除本图水域标记？', desc: '清掉后本图视为全图水域，全域鱼热点不再受水域裁剪。', actions: [
        { label: '取消', kind: 'ghost', onClick: () => resolve(false) },
        { label: '清除', kind: 'danger', onClick: () => resolve(true) },
      ], onClose: () => resolve(false) }));
      if (!ok) return;
      try {
        await post('/api/fish/water', { loc, cells: [] });
        await loadWater();
        toast('已清除水域标记，本图按全图水域处理');
      } catch (e) { toast(errText(e), 'bad'); }
    }, 'danger sm', { icon: 'trash' });
    const waterSaveBtn = btn('保存水域', saveWater, 'primary sm');
    const waterVisBtn = btn(S.waterVisible ? '隐藏水域' : '显示水域', () => {
      S.waterVisible = !S.waterVisible;
      waterVisBtn.textContent = S.waterVisible ? '隐藏水域' : '显示水域';
      waterVisBtn.classList.toggle('primary', S.waterVisible);
      drawWater();
    }, S.waterVisible ? 'sm primary' : 'sm', { title: '在鱼群地图上开关已编辑的水域（斜线填充）' });

    // 整图配置导入/导出：导出写到地图贴图同级的 ref/fish_paint 或 ref/water_paint，
    // 导入读本地 JSON 并覆盖当前地图；两种画笔共用这组按钮，按 format 分流。
    const fileInput = h('input', { type: 'file', accept: '.json,application/json', style: { display: 'none' } });
    fileInput.addEventListener('change', async (e) => {
      const f = e.target.files && e.target.files[0];
      if (!f) return;
      let payload;
      try {
        payload = JSON.parse(await f.text());
      } catch (err) { toast('JSON 解析失败：' + errText(err), 'bad'); e.target.value = ''; return; }
      const fishFile = payload && payload.format === 'rf4-fish-paint';
      const waterFile = payload && payload.format === 'rf4-water-paint';
      if (!fishFile && !waterFile) { toast('不是画笔导出的 JSON（format 字段不正确）', 'bad'); e.target.value = ''; return; }
      const ok = await new Promise((resolve) => dialog({
        title: '导入并覆盖当前地图配置？',
        desc: `将从 ${f.name} 导入${fishFile ? '鱼群' : '水域'}配置，覆盖当前地图「${loc}」的现有配置，不能撤销。建议先点「导出 JSON」备份。`,
        actions: [
          { label: '取消', kind: 'ghost', onClick: () => resolve(false) },
          { label: '导入覆盖', kind: 'danger', onClick: () => resolve(true) },
        ],
        onClose: () => resolve(false),
      }));
      e.target.value = '';
      if (!ok) return;
      try {
        const res = await post(fishFile ? '/api/fish/paint/import' : '/api/fish/water/import', { loc, bundle: payload });
        if (fishFile) {
          if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
          S.dirty = false;
          await reload();
          refreshProps(); refreshList(); drawPaint(); drawActive(); updateSideStats();
          toast(`已导入 ${res.rows ?? 0} 条鱼的配置`);
        } else {
          S.waterDirty = false;
          await loadWater();
          await reload();
          toast(`已导入 ${res.cells ?? 0} 格水域${Number(res.trim_cells) ? `，裁剪了 ${res.trim_cells} 个水外热点格` : ''}`);
        }
        refreshInspectIfOpen();
      } catch (err) { toast(errText(err), 'bad'); }
    });
    const exportBtn = btn('导出 JSON', async () => {
      try {
        const url = (isWater ? '/api/fish/water/export?loc=' : '/api/fish/paint/export?loc=') + encodeURIComponent(loc);
        const res = await api(url);
        toast(`已导出 ${res.file}：${res.path}`);
      } catch (err) { toast(errText(err), 'bad'); }
    }, 'sm', { title: '把当前地图的完整配置写成 JSON 文件，放在地图贴图同级的 ref/fish_paint 或 ref/water_paint 文件夹，供其他玩家传递' });
    const importBtn = btn('导入 JSON', () => fileInput.click(), 'sm', { title: '从本地 JSON 导入配置，覆盖当前地图的对应配置（会先弹窗确认）' });
    if (isWater) {
      actions.replaceChildren(waterSaveBtn, clearWaterBtn, exportBtn, importBtn, fileInput);
      side.replaceChildren(
        h('div', { class: 'zside-head' }, h('b', { class: 'grow', text: '水域画笔' }), badge(loc)),
        h('div', { class: 'zside-body' }, waterPanel,
          callout('info', '绿色=流动河水、蓝色=海水、棕色=单独池塘、黄色=断头河；水深 1 单位 = 1 米，对应 alpha 0–255。水域决定鱼的落点范围：全域鱼热点只能涂在水域格内，保存水域时会自动裁掉落在水外的热点；没涂水域则视为全图水域。画笔大小在左侧工具栏下方调整，与鱼群画笔共用同一套笔刷。「导出 JSON」把整图水域写到地图贴图同级的 ref/water_paint 文件夹，「导入 JSON」用本地文件覆盖本图水域。')));
    } else {
      actions.replaceChildren(saveBtn, resetBtn, syncBtn, hotBtn,
        h('div', { class: 'zmap-action-sep' }), exportBtn, importBtn, fileInput, waterVisBtn);
      const fishPane = h('div', { class: 'zside-body', style: { display: S.rightTab === 'fish' ? '' : 'none' } },
          h('div', { class: 'zsec' }, h('div', { class: 'zsec-title', text: '画笔设置' }, statsEl), search, h('div', { class: 'card' }, list)),
          props,
          zoneSec,
          callout('info', h('div', { style: { display: 'grid', gap: '6px' } },
            h('div', { text: `① 权重：只有基础权重有上限 1–${W_MAX}，输入框直接填数，越高这条鱼越多（地图透明度 1→alpha 21、${W_MAX}→alpha 150）；热点倍率无固定上限但有动态上限——涂热点或调倍率都必须保证非热点格折算后权重不低于 1，超了就会被拦下并提示。热点权重 = 基础权重 × 生效倍率，是只读结果、不是独立参数；默认倍率按稀有度分档：极其罕见×3、罕见×6、普通×12；没有热点区的鱼显示 1，手改过的倍率会保留并照常参与计算。` }),
            h('div', { text: '② 涂色：左侧切「活动区画笔 / 热点区画笔」——活动区涂这条鱼在哪些格出鱼（自动切区域模式），热点区涂零和聚团格；橡皮作用对象跟随当前画笔。先选鱼再涂，多选时各鱼按自己的基础权重落格；描窄河沟可切「单格」。' }),
            h('div', { text: '③ 生态口径：第一层是基础权重经手涂热点与窝料的零和搬运，总权重（抽象鱼数）守恒、不造鱼；第二层拿零和结果叠钓点/天气/水温/昼夜/拟饵，得到落饵点真实在场的鱼，再按食性分档抽吃饵鱼。环境只改咬钩意愿不改鱼的位置；概率分母是落饵点全部在场鱼的权重和（含不吃这款饵的鱼），分子才是吃饵鱼份额。' }),
            h('div', { text: '④ 热点规则：区域鱼热点只能涂在自己的活动区内，且至少留 1 格活动区在热点之外；全域/深水鱼热点只能涂在已涂水域格（水域更新会裁掉水外热点）。每条鱼可单独开关热点、单独改倍率。' }),
            h('div', { text: '⑤ 点位与分组：白心黑环是每条鱼自身的官服证据点位，纯视觉提示、不与同科共享、不参与排布。鱼列表「分组」把同科鱼归到一起：同组共用涂色格与热点格，拆组只清归属不清数据，新组员自动继承组内数据。' }),
            h('div', { text: '⑥ 鱼情查询：左侧鼠标箭头默认选中。右侧切「鱼种」页选一条鱼、或切「鱼饵」页筛出并选一款饵，再用箭头点地图上的有效水域格，即打开可拖动的鱼情浮框——选鱼时按好/中/差三档列出这条鱼在该格会吃的所有饵（含饵效强度、证据等级、官服占比、真实权重与抽中比例）；选饵时列出该饵在该格的适口鱼；都没选则展示本格全部在场鱼及真实权重。鱼饵条目也能直接拖到地图格、或拖到已打开的浮框里直接刷新；浮框里可删除鱼饵恢复点位鱼展示。浮框顶部常显格子映射坐标与本格总真实权重，可关闭、可拖动避让。' }),
            h('div', { text: '⑦ 保存与交换：涂色/权重/热点/分组/点位/参数任何改动都会自动写库并让浮框重算，右侧「保存」只是离开页面时的兜底。「导出 JSON」写到 ref/fish_paint，「导入 JSON」用本地文件覆盖本图配置（兼容旧格式）。' }),
          )));
      // 页签直接在右侧栏顶部自绘：不依赖通用 .tabs 样式，保证「鱼饵」始终可见可点。
      const rightTabBtns = {};
      const paintRightTabs = () => {
        for (const [k, btnEl] of Object.entries(rightTabBtns)) {
          const on = k === S.rightTab;
          btnEl.classList.toggle('on', on);
          btnEl.setAttribute('aria-selected', String(on));
          btnEl.style.background = on ? 'var(--accent)' : 'var(--surface-3)';
          btnEl.style.color = on ? 'var(--accent-ink)' : 'var(--text-2)';
        }
      };
      const switchRightTab = (v) => {
        S.rightTab = v;
        fishPane.style.display = v === 'fish' ? '' : 'none';
        baitPane.style.display = v === 'bait' ? '' : 'none';
        paintRightTabs();
        if (v === 'bait') loadBaitItems();
      };
      const rightTabBtn = (key, label, iconPath, title) => (rightTabBtns[key] = h('button', {
        type: 'button', role: 'tab', class: 'on', title, 'aria-selected': 'true',
        style: { flex: '1', height: '34px', display: 'flex', gap: '7px', alignItems: 'center', justifyContent: 'center',
          border: '0', borderRadius: '7px', fontWeight: '600', cursor: 'pointer' },
        onclick: () => switchRightTab(key),
      }, svg(iconPath, 16), h('span', { text: label })));
      const rightTabs = h('div', {
        class: 'zmap-right-tabs', role: 'tablist',
        style: { flex: 'none', display: 'flex', gap: '6px', padding: '8px 12px', borderBottom: '1px solid var(--line)', background: 'var(--surface-2)' },
      },
        rightTabBtn('fish', '鱼种', SVG.fishSingle, '鱼种页：选鱼后点地图格子，查这条鱼的三档适口饵排名'),
        rightTabBtn('bait', '鱼饵', SVG.bait, '鱼饵页：筛选并选中鱼饵，点格子或拖到地图查这款饵的适口鱼'));
      paintRightTabs();
      side.replaceChildren(
        h('div', { class: 'zside-head' }, h('b', { class: 'grow', text: '鱼群画笔' }), badge(loc)),
        rightTabs, fishPane, baitPane);
    }
  }

  function confirmClear() {
    return new Promise((resolve) => {
      let settled = false;
      const done = (v) => { if (!settled) { settled = true; resolve(v); } };
      dialog({ title: '清空整张地图的画笔配置？', desc: '这张地图所有鱼的画笔分布都会被删除，不能撤销。', actions: [
        { label: '取消', kind: 'ghost', onClick: () => done(false) },
        { label: '清空', kind: 'danger', onClick: () => done(true) },
      ], onClose: () => done(false) });
    });
  }

  async function saveAll() {
    // 兜底保存：正常改动已由 markDirty 自动写库，这里处理自动保存尚未完成的尾部改动。
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
    const saveSeq = S.changeSeq || 0;
    // 只保存真正改过的鱼。只选中查看属性生成的占位配置（touched=false）不发；
    // 切成区域却没涂格子的配置后端会拒绝（至少要涂一个格子），必须跳过或改删。
    const toSave = [], toDelete = [];
    for (const [key, cfg] of S.cfg) {
      if (!cfg.touched) continue;
      if (cfg.mode === 'area' && !cfg.cells.size) {
        // 分了组但还没涂格子的鱼：退回全域保存，保住分组字段，下次涂色会自动切回区域。
        if (cfg.group) { cfg.mode = 'global'; toSave.push([key, cfg]); }
        else if (cfg.persisted) toDelete.push(key);
        else S.cfg.delete(key);
        continue;
      }
      toSave.push([key, cfg]);
    }
    if (!toSave.length && !toDelete.length) { toast('还没有实际改动任何鱼（只选中不算配置）', 'bad'); return; }
    try {
      for (const [key, cfg] of toSave) {
        await post('/api/fish/paint', cfgBody(key, cfg));
        cfg.persisted = true;
      }
      for (const key of toDelete) {
        await post('/api/fish/paint/delete', { loc, fish_key: key });
        S.cfg.delete(key);
      }
      if (saveSeq !== (S.changeSeq || 0)) {
        S.dirty = true;
        toast('保存期间产生了新的修改，旧请求已提交，新改动仍保留为待保存', 'warn');
        return;
      }
      S.dirty = false;
      refreshProps(); refreshList(); drawPaint(); drawActive(); updateSideStats();
      refreshInspectIfOpen();
      toast(`已保存 ${toSave.length} 条鱼${toDelete.length ? '，删除 ' + toDelete.length + ' 条空配置' : ''}`);
    } catch (e) { toast(errText(e), 'bad'); }
  }

  async function reload() {
    const [data, boostData] = await Promise.all([
      api('/api/fish/paint?loc=' + encodeURIComponent(loc)).catch(() => ({ rows: [] })),
      api('/api/fish/paint/boosts?loc=' + encodeURIComponent(loc)).catch(() => ({ rows: {} })),
    ]);
    S.boosts = boostData && boostData.rows ? boostData.rows : {};
    fishPresetW.clear();
    for (const [key, w] of Object.entries(data.presets || {})) fishPresetW.set(key, Number(w));
    S.cfg.clear();
    for (const p of (data.rows || [])) {
      const cells = new Map();
      for (const c of (p.cells || [])) cells.set(cellKey(c[0], c[1]), clampW(c[2]));
      const points = new Set();
      for (const c of (p.zone_points || [])) points.add(cellKey(c[0], c[1]));
      const zoneCells = new Set();
      for (const c of (p.zone_cells || [])) zoneCells.add(cellKey(c[0], c[1]));
      const zoneEnabled = typeof p.zone_enabled === 'boolean' ? p.zone_enabled : (p.mode === 'area');
      S.cfg.set(p.fish_key, { mode: p.mode, weight: clampW(p.weight), color: p.color || autoColor(p.fish_key),
        deep_min_m: p.deep_min_m, cells, zoneCells, touched: true, persisted: true,
        group: p.group || '', zoneEnabled, points });
    }
    if (S.active && !S.cfg.has(S.active)) { /* 仍可编辑新鱼 */ }
  }

  paintViewBar();
  // 先按当前视图渲染右侧配置区与操作按钮，再设默认工具（活动区/热点区=箭头，水域=画笔）。
  switchView(S.ecoView);
  await reload();
  await loadWater();
  drawPaint();

  let mapArea;
  if (canDraw) mapArea = h('div', { class: 'zmap-main' }, viewBar, mapBox);
  else mapArea = h('div', { class: 'zmap-main' }, viewBar,
    callout('info', kind === 'sea' ? '挪威海不划分鱼群画笔，按全图鱼种出鱼。' : '这张地图没有可用的纸地图，无法在图上涂色。'));
  // VS 官方 theme-aerial.css 把 .zmap 强制改成单列，右侧详情栏会掉到底部；
  // 用专用 eco-zmap 类配合 app.css 末尾的兼容覆盖层，保证地图+右侧详情始终两列。
  return h('div', { class: 'zmap eco-zmap' + (canDraw ? '' : ' no-map') }, mapArea, inspectBox, side);
}

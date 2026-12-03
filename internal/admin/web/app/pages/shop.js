// 商店：直接在表格里改价格和库存，底部统一保存（管理中心原版逻辑）。
import { h, api, apiList, post, toast, errText, pageHead, badge, btn, empty, loading, Form, savebar, setLeaveGuard, searchBox, debounce, confirmDialog, fmt, navigate, render, toggleEl } from '../core.js';
import { itemIcon } from '../widgets.js';

const money = (c) => (Number(c || 0) / 100).toFixed(2).replace(/\.00$/, '');
let Q = '';
let ONLY_CHANGED = false;
// 异常判定：库存为 1/1000 或双价为 0（与同步接口的 only_abnormal 同口径）。
const isAbnormal = (x) => x.stock === 1 || x.stock === 1000 || (x.silver === 0 && x.gold === 0);
let ONLY_ABNORMAL = false;
let BRAND = '';
let GEARKIND = '';

// 商店 ID 前缀 → 店铺类型。认不出的品牌店保留原 ID。
const STORE_KIND = [
  [/^fishing_?store/, '渔具店'], [/^food_?store/, '食品店'], [/^tool_store/, '工具店'], [/^workshop/, '工坊'], [/^boatstation/, '船坞'],
  [/^atm/, '取款机'], [/^admin/, '管理处'], [/^monkeycola/, '饮料售货机'], [/^ny_?ba+za+r/i, '新年集市'], [/^cafestore/, '咖啡馆'],
  [/^bakery/, '面包店'], [/^craft_baits/, '饵料制作'], [/^craft_lures/, '拟饵制作'], [/^farmstore/, '农场商店'], [/^fishstore/, '鱼店'],
  [/^housestore/, '房屋商店'], [/^milkstore/, '乳品店'], [/^sawmill/, '锯木厂'], [/^mill/, '磨坊'], [/^paseka/, '养蜂场'],
  [/^rentbike/, '租车'], [/^tours/, '旅行社'], [/^arbuz/, '西瓜摊'],
];
const storeKind = (id) => (STORE_KIND.find(([re]) => re.test(id)) || [null, ''])[1];
let MAP = '';

export default async function shop(params) {
  const [stores, areas] = await Promise.all([apiList('/api/stores'), api('/api/fish/areas').catch(() => [])]);
  const mapName = Object.fromEntries((Array.isArray(areas) ? areas : areas.areas || []).map((a) => [a.level, a.loc]));
  const storeId = params[0] && stores.some((s) => s.store_id === params[0]) ? params[0] : (stores[0] && stores[0].store_id);
  const cur = stores.find((s) => s.store_id === storeId);
  if (cur) MAP = cur.map_key || '';
  const maps = [...new Set(stores.map((s) => s.map_key || ''))].sort((a, b) => a.localeCompare(b));
  const mapLabel = (k) => mapName[k] || (k ? k.replace(/^level_\d+_/, '') : '其他');
  const listBox = h('div', { class: 'list' });
  const drawList = () => listBox.replaceChildren(...stores.filter((s) => (s.map_key || '') === MAP).map((s) => {
    const kind = storeKind(s.store_id);
    return h('div', { class: 'list-item clickable' + (s.store_id === storeId ? ' on' : ''), onclick: () => navigate('shop', s.store_id) },
      h('div', { class: 'grow' }, h('div', { class: 'title', text: kind || s.store_id }), h('div', { class: 'sub', text: (kind ? s.store_id + ' · ' : '') + `${s.item_count} 件商品` })),
      s.override_count ? badge(`改过 ${s.override_count}`, 'warn') : null);
  }));
  const mapSel = h('select', { class: 'select', onchange: (e) => { MAP = e.target.value; drawList(); } },
    maps.map((k) => h('option', { value: k, text: `${mapLabel(k)}（${stores.filter((s) => (s.map_key || '') === k).length}）`, selected: k === MAP })));
  drawList();

  // 新增：同步卡片（与「消耗品效果 · 叠加规则」同款）。目标由服务端按 is_fishing 判定。
  const fishingCount = stores.filter((s) => s.is_fishing).length;
  const syncInputs = {};
  const mkSync = (key, labelText, helpText, checked) => {
    const input = h('input', { type: 'checkbox' });
    input.checked = checked;
    syncInputs[key] = input;
    return h('div', { style: { padding: '10px 0' } },
      h('label', { class: 'toggle', style: { display: 'inline-flex', alignItems: 'center', gap: '8px' } },
        input, h('span', { class: 'track' })),
      h('div', { class: 'title', style: { marginTop: '6px' }, text: labelText }),
      h('div', { class: 'small text-2', text: helpText }));
  };
  const syncBtn = btn('执行同步', async () => {
    const fields = { silver: syncInputs.silver.checked, gold: syncInputs.gold.checked, stock: syncInputs.stock.checked };
    if (!fields.silver && !fields.gold && !fields.stock) { toast('至少选择一个要同步的字段', 'bad'); return; }
    if (!(await confirmDialog({
      title: '同步钓鱼站价格？', danger: true, confirm: '执行同步',
      desc: `以本店为源，把选中的字段写到其它 ${Math.max(0, fishingCount - 1)} 家钓鱼站（共 ${fishingCount} 家，与管理工具默认选中一致）。只写覆盖表，不改原始数据。`,
    }))) return;
    syncBtn.disabled = true;
    try {
      const res = await post('/api/stores/items/sync', {
        source: storeId, fields, only_abnormal: syncInputs.abnormal.checked,
      });
      toast(`已同步 ${res.affected} 件到 ${res.targets} 家钓鱼站`);
      setTimeout(render, 200);
    } catch (e) { toast(errText(e), 'bad'); } finally { syncBtn.disabled = false; }
  }, 'sm');
  const syncPanel = h('div', { class: 'card card-pad', style: { marginBottom: '14px' } },
    h('div', { class: 'row', style: { alignItems: 'flex-start' } },
      h('div', { class: 'grow' },
        h('h4', { style: { margin: '0 0 4px' }, text: '同步到所有地图的钓鱼站' }),
        h('div', { class: 'small text-2', text: `以本店价格为准，批量写到其它钓鱼站；目标由服务端按 is_fishing 判定（当前 ${fishingCount} 家，与管理工具默认选中一致）。保存后立即生效。` }),
        h('div', { class: 'grid-2' },
          mkSync('silver', '同步银币价', '把本店的银币价写到目标钓鱼站。', true),
          mkSync('gold', '同步金币价', '把本店的金币价写到目标钓鱼站。', true),
          mkSync('stock', '同步库存', '默认关闭；开启后库存也一并覆盖。', false),
          mkSync('abnormal', '只覆盖异常商品', '开启后只写库存 1/1000 或双价为 0 的行，正常商品不动。', true))),
      syncBtn));

  const side = h('div', { class: 'card master' }, h('div', { style: { padding: '12px' } }, h('div', { class: 'field' }, h('label', { text: '地图' }), mapSel)), listBox);
  // 同步面板与商品表格同处右栏、等宽；tableHost 单独承载表格，加载时不覆盖同步面板。
  const tableHost = h('div', {}, loading(6));
  const main = h('div', {}, syncPanel, tableHost);
  const root = h('div', { class: 'page' },
    pageHead(cur ? `商店 · ${mapLabel(cur.map_key)} · ${storeKind(cur.store_id) || cur.store_id}` : '商店', '修改商品价格和库存，保存后立即生效。库存卖完会自动补到 1000。'),
    h('div', { class: 'master-detail', style: { gridTemplateColumns: '240px minmax(0,1fr)' } }, side, main));
  if (!storeId) { tableHost.replaceChildren(h('div', { class: 'card' }, empty('没有商店数据'))); return root; }

  // 原版保存逻辑：Form + 底部浮动 savebar，统一保存。
  const form = new Form();
  let items = [];
  savebar(form, {
    label: '',
    onSave: async (values) => {
      const touched = new Set(Object.keys(values).map((k) => k.split('|')[0]));
      for (const id of touched) {
        await post('/api/stores/items/update', {
          store_id: storeId, item_id: id,
          silver: Math.round(+form.value(id + '|silver') * 100), gold: Math.round(+form.value(id + '|gold') * 100), stock: Math.floor(+form.value(id + '|stock')),
        });
      }
      toast(`已保存 ${touched.size} 件商品`);
      setTimeout(render, 200);
    },
  });
  setLeaveGuard(() => form.isDirty());

  const tbody = h('tbody');
  const count = h('span', { class: 'muted small' });
  const filtersBox = h('span', { class: 'row', style: { gap: '8px' } });
  const drawFilters = () => filtersBox.replaceChildren(
    h('select', { class: 'select', style: { width: '130px' }, onchange: (e) => { BRAND = e.target.value; draw(); } },
      h('option', { value: '', text: '所有品牌' }), ...[...new Set(items.map((x) => x.brand).filter(Boolean))].sort().map((b) => h('option', { value: b, text: b, selected: b === BRAND }))),
    h('select', { class: 'select', style: { width: '110px' }, onchange: (e) => { GEARKIND = e.target.value; draw(); } },
      h('option', { value: '', text: '所有钓具' }), ...[...new Set(items.map((x) => x.gear_kind).filter(Boolean))].sort().map((g) => h('option', { value: g, text: g, selected: g === GEARKIND }))));
  drawFilters();
  const cell = (x, field, value, def) => {
    const key = x.item_id + '|' + field;
    let f = form.fields.get(key);
    if (!f) f = form.field({ key, label: field, kind: field === 'stock' ? 'int' : 'float', min: 0 }, value);
    const input = h('input', { class: 'input num', style: { width: '110px' }, value: f.input ? f.input.value : f.original, placeholder: def, oninput: () => form.refresh() });
    f.input = input;
    f.row = input;
    return h('td', {}, input, h('span', { class: 'sub', text: '默认 ' + def }));
  };
  const draw = () => {
    const rows = items.filter((x) =>
      (!ONLY_CHANGED || x.has_override) &&
      (!ONLY_ABNORMAL || isAbnormal(x)) &&
      (!BRAND || (x.brand || '') === BRAND) &&
      (!GEARKIND || (x.gear_kind || '') === GEARKIND));
    count.textContent = `显示 ${rows.length} / ${items.length} 件`;
    tbody.replaceChildren(...(rows.length ? rows.map((x) => h('tr', { style: isAbnormal(x) ? { background: 'var(--warn-soft)' } : {} },
      h('td', {}, h('div', { class: 'row', style: { flexWrap: 'nowrap' } }, itemIcon(x.item_id), h('div', {}, h('b', { text: x.name || x.item_id }), h('span', { class: 'sub mono', text: x.item_id })))),
      cell(x, 'silver', money(x.silver), money(x.base_silver)),
      cell(x, 'gold', money(x.gold), money(x.base_gold)),
      cell(x, 'stock', String(x.stock), fmt(x.base_stock)),
      h('td', {}, h('div', { class: 'row', style: { flexWrap: 'nowrap' } },
        isAbnormal(x) ? badge('异常', 'warn') : null,
        x.has_override ? badge('已修改', 'warn') : null,
        x.has_override ? btn('恢复默认', async () => {
          if (!(await confirmDialog({ title: `把「${x.name || x.item_id}」恢复默认？`, desc: '价格和库存回到游戏自带的数值。', confirm: '恢复' }))) return;
          try { await post('/api/stores/items/reset', { store_id: storeId, item_id: x.item_id }); toast('已恢复默认'); load(); } catch (e) { toast(errText(e), 'bad'); }
        }, 'ghost sm')) : null))) : [h('tr', {}, h('td', { colspan: 5 }, empty(Q || ONLY_CHANGED || ONLY_ABNORMAL ? '没有符合条件的商品' : '这个商店没有商品')))]));
  };
  async function load() {
    try {
      items = await apiList('/api/stores/items?limit=1000&store_id=' + encodeURIComponent(storeId) + '&q=' + encodeURIComponent(Q));
      BRAND = ''; GEARKIND = ''; drawFilters(); draw();
    } catch (e) { tbody.replaceChildren(h('tr', {}, h('td', { colspan: 5 }, empty('读取失败', errText(e))))); }
  }
  tableHost.replaceChildren(h('div', { class: 'card card-pad' },
    h('div', { class: 'row', style: { marginBottom: '14px' } },
      h('div', { class: 'grow', style: { maxWidth: '380px' } }, searchBox('搜索商品名称', debounce((v) => {
        if (form.isDirty()) { toast('先保存或放弃当前修改，再搜索', 'bad'); return; }
        Q = v; load();
      }, 300), Q)),
      filtersBox,
      toggleEl({ checked: ONLY_ABNORMAL, label: '只看异常', onChange: (v) => { ONLY_ABNORMAL = v; draw(); } }),
      toggleEl({ checked: ONLY_CHANGED, label: '只看改过的', onChange: (v) => { ONLY_CHANGED = v; draw(); } }),
      h('span', { class: 'spacer' }), count),
    h('div', { class: 'table-wrap', style: { maxHeight: 'calc(100vh - 260px)' } }, h('table', { class: 'table' },
      h('thead', {}, h('tr', {}, h('th', { text: '商品' }), h('th', { text: '银币价' }), h('th', { text: '金币价' }), h('th', { text: '库存' }), h('th', {}))), tbody))));
  await load();
  return root;
}

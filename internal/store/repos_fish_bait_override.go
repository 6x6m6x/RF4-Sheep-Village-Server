package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
)

// NormalizeBaitFishName 去掉水域鱼名里的 BOM 和首尾空白，保留别名差异
// （PR757）。这样同一鱼种在不同地图的 BOM/空白写法能命中同一条覆盖规则。
func NormalizeBaitFishName(name string) string {
	return strings.TrimSpace(strings.ReplaceAll(name, "\ufeff", ""))
}

// BaitRuleName 沿用内置规则的匹配方式，用于查规则和辨认渔获表旧名。
func BaitRuleName(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\ufeff', '(', ')', '（', '）':
			return -1
		case '鯡':
			return '鲱'
		case '鮭':
			return '鲑'
		case '鰻':
			return '鳗'
		case '鳌':
			return '螯'
		case '鮟':
			return '𩽾'
		case '鱇':
			return '𩾌'
		}
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// FishBaitOverride 是管理后台对某个鱼种饵料规则的覆盖。
// 存在且 enabled=1 时整体覆盖编译期内置规则；删除记录即恢复默认。
type FishBaitOverride struct {
	FishZh     string     `json:"fish_zh"`
	Allow      []string   `json:"allow"`
	Deny       []string   `json:"deny"`
	BottomOnly []string   `json:"bottom_only"`
	Condition  string     `json:"condition"`
	Groups     [][]string `json:"groups"`
	RotateSec  int64      `json:"rotate_sec"`
	RotateMode string     `json:"rotate_mode"`
	Enabled    bool       `json:"enabled"`
	UpdatedBy  string     `json:"updated_by"`
	UpdatedTs  float64    `json:"updated_ts"`
}

// ListFishBaitOverrides 读取全部覆盖记录，每个规范键保留一条（PR757）。
func (d *DB) ListFishBaitOverrides(ctx context.Context) ([]FishBaitOverride, error) {
	latest, err := d.baitOverridesByKey(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]FishBaitOverride, 0, len(latest))
	for _, name := range slices.Sorted(maps.Keys(latest)) {
		out = append(out, latest[name])
	}
	return out, nil
}

// baitOverridesByKey 按归一化鱼名归并覆盖记录。停用也是一次更新；同一时间
// 优先规范键，其余保留原键排序的第一条。
func (d *DB) baitOverridesByKey(ctx context.Context) (map[string]FishBaitOverride, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT fish_zh,allow_json,deny_json,bottom_json,condition,
		       groups_json,rotate_sec,rotate_mode,enabled,updated_by,updated_ts
		FROM fish_bait_override WHERE fish_zh IS NOT NULL ORDER BY fish_zh`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	latest := make(map[string]FishBaitOverride)
	for rows.Next() {
		var o FishBaitOverride
		var allow, deny, bottom, groups string
		var enabled int
		if err := rows.Scan(&o.FishZh, &allow, &deny, &bottom, &o.Condition,
			&groups, &o.RotateSec, &o.RotateMode, &enabled, &o.UpdatedBy, &o.UpdatedTs); err != nil {
			return nil, err
		}
		name := NormalizeBaitFishName(o.FishZh)
		if name == "" {
			continue
		}
		if prev, ok := latest[name]; ok {
			if o.UpdatedTs < prev.UpdatedTs || (o.UpdatedTs == prev.UpdatedTs && o.FishZh != name) {
				continue
			}
		}
		o.FishZh = name
		o.Allow = decodeStringList(allow)
		o.Deny = decodeStringList(deny)
		o.BottomOnly = decodeStringList(bottom)
		o.Groups = decodeStringGroups(groups)
		o.Enabled = enabled != 0
		latest[name] = o
	}
	return latest, rows.Err()
}

// legacyBaitNames 找出图鉴名与渔获表旧名的对应关系。只接受同水域、同鱼种
// 且原本匹配同一规则的写法，避免把其他鱼或相似名字当作旧配置。
func (d *DB) legacyBaitNames(ctx context.Context) (map[string]string, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT DISTINCT w.fish_zh, l.name_zh FROM loc_wiki_fish w
		JOIN loc_fish l USING (loc,fish_key)
		WHERE w.fish_zh <> l.name_zh ORDER BY l.name_zh`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := make(map[string]string)
	for rows.Next() {
		var wiki, old string
		if err := rows.Scan(&wiki, &old); err != nil {
			return nil, err
		}
		wiki, old = NormalizeBaitFishName(wiki), NormalizeBaitFishName(old)
		if wiki != "" && old != "" && wiki != old && BaitRuleName(wiki) == BaitRuleName(old) {
			names[wiki] = old
		}
	}
	return names, rows.Err()
}

const baitResetPrefix = "bait-reset:"

// FishBaitOverridesByName 供后台列表和判鱼缓存共用：图鉴名有记录时（含停用）
// 以它为准，旧名只参与读取并保留原键以免再次转用。
func (d *DB) FishBaitOverridesByName(ctx context.Context) (map[string]FishBaitOverride, error) {
	overrides, err := d.baitOverridesByKey(ctx)
	if err != nil || len(overrides) == 0 {
		return overrides, err
	}
	names, err := d.legacyBaitNames(ctx)
	if err != nil {
		return nil, err
	}
	for wiki, old := range names {
		o := overrides[old]
		if _, exact := overrides[wiki]; exact || o.FishZh != old || !o.Enabled {
			continue
		}
		reset, _, err := d.KVGet(ctx, baitResetPrefix+wiki)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if reset != old {
			overrides[wiki] = o
		}
	}
	return overrides, nil
}

// SaveFishBaitOverride 写入或替换一个鱼种的覆盖。
func (d *DB) SaveFishBaitOverride(ctx context.Context, o FishBaitOverride, by string) error {
	mode := strings.TrimSpace(o.RotateMode)
	if mode != "strict" {
		mode = "soft"
	}
	if o.RotateSec < 0 {
		o.RotateSec = 0
	}
	enabled := int64(0)
	if o.Enabled {
		enabled = 1
	}
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO fish_bait_override(fish_zh,allow_json,deny_json,bottom_json,condition,
			groups_json,rotate_sec,rotate_mode,enabled,updated_by,updated_ts)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(fish_zh) DO UPDATE SET
			allow_json=excluded.allow_json, deny_json=excluded.deny_json,
			bottom_json=excluded.bottom_json, condition=excluded.condition,
			groups_json=excluded.groups_json, rotate_sec=excluded.rotate_sec,
			rotate_mode=excluded.rotate_mode, enabled=excluded.enabled,
			updated_by=excluded.updated_by, updated_ts=excluded.updated_ts`,
		o.FishZh,
		encodeStringList(o.Allow), encodeStringList(o.Deny), encodeStringList(o.BottomOnly),
		strings.TrimSpace(o.Condition),
		encodeStringGroups(o.Groups), o.RotateSec, mode, enabled, by, float64(time.Now().Unix()))
	return err
}

// DeleteFishBaitOverride 删除一个鱼种的覆盖（恢复默认）。
func (d *DB) DeleteFishBaitOverride(ctx context.Context, fishZh string) (int64, error) {
	res, err := d.SQL.ExecContext(ctx, `DELETE FROM fish_bait_override WHERE fish_zh=?`, fishZh)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteAllFishBaitOverrides 删除全部覆盖（整表恢复默认）。
func (d *DB) DeleteAllFishBaitOverrides(ctx context.Context) (int64, error) {
	res, err := d.SQL.ExecContext(ctx, `DELETE FROM fish_bait_override`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func encodeStringList(v []string) string {
	clean := make([]string, 0, len(v))
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			clean = append(clean, s)
		}
	}
	b, _ := json.Marshal(clean)
	return string(b)
}

func decodeStringList(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func encodeStringGroups(v [][]string) string {
	clean := make([][]string, 0, len(v))
	for _, group := range v {
		row := make([]string, 0, len(group))
		for _, s := range group {
			if s = strings.TrimSpace(s); s != "" {
				row = append(row, s)
			}
		}
		if len(row) > 0 {
			clean = append(clean, row)
		}
	}
	b, _ := json.Marshal(clean)
	return string(b)
}

func decodeStringGroups(raw string) [][]string {
	out := [][]string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = [][]string{}
	}
	return out
}

-- 活跃倍率按鱼种独立配置：按 (水域,鱼种) 的权重稀有度分档决定区内活跃倍率。
-- 2026-12-01 用户拍板分档，2026-12-02 重设默认强度：极其罕见(权重1~5)×3、罕见(6~12)×6、普通(13+)×12。
-- 这是持久配置（真源），与 3 天重掷的 fish_active_zone.temp_weight 快照解耦：
-- 判鱼/生成活跃区都读本表，重掷不会被全局 boost 覆盖；后台可单鱼改倍率。
-- rarity_class: 1=极其罕见 2=罕见 4=普通（标签沿用历史编号，不等于倍率数值）。
-- 默认倍率：极其罕见3、罕见6、普通12；00089 会把已导入行同步到该口径。
CREATE TABLE IF NOT EXISTS fish_active_boost(
    loc          TEXT    NOT NULL,
    fish_key     TEXT    NOT NULL,
    boost        REAL    NOT NULL DEFAULT 12,
    rarity_class INTEGER NOT NULL DEFAULT 4,
    source       TEXT    NOT NULL DEFAULT '',
    updated_ts   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(loc, fish_key)
);
CREATE INDEX IF NOT EXISTS idx_fish_active_boost_loc ON fish_active_boost(loc);

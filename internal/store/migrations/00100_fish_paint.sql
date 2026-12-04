-- 鱼群画笔分布（以鱼为中心）：每条鱼在一张地图上有一种分布模式：
--   global 全域（默认，全图按 weight 出鱼）；
--   deep   深水（落点水深 >= deep_min_m 才按 weight 出鱼；水深为模拟值，见 fishSpotEnvironment）；
--   area   区域（只在涂过色的 8m 网格按每格权重出鱼，可多格不同权重）。
-- 同一格同一鱼后涂覆盖先涂；不同鱼的格子可重叠。color 为自选展示色。
CREATE TABLE IF NOT EXISTS fish_paint(
    loc         TEXT    NOT NULL,
    fish_key    TEXT    NOT NULL,
    mode        TEXT    NOT NULL DEFAULT 'global',
    weight      INTEGER NOT NULL DEFAULT 100,
    color       TEXT    NOT NULL DEFAULT '',
    deep_min_m  REAL    NOT NULL DEFAULT 8,
    cells_json  TEXT    NOT NULL DEFAULT '',
    enabled     INTEGER NOT NULL DEFAULT 1,
    updated_ts  INTEGER NOT NULL DEFAULT 0,
    updated_by  TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY(loc, fish_key)
);
CREATE INDEX IF NOT EXISTS idx_fish_paint_loc ON fish_paint(loc);

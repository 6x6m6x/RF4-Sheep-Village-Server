-- 水域标记（画笔页同款涂色）：每张图由用户手动涂出水域，供全域鱼的临时活跃区取中心。
-- kind: river=流动河水(绿) / sea=海水(蓝) / pond=单独池塘(棕) / dead=不流动的断头河(黄)
-- depth: 0~255，1 单位 = 1 米；对应编辑器里该颜色 alpha 通道，0 视为未涂水。
-- 当前只约束活跃区落点，水深/水型留给后续生态详细设计使用。
CREATE TABLE IF NOT EXISTS fish_water_mask(
    loc         TEXT    NOT NULL,
    gx          INTEGER NOT NULL,
    gz          INTEGER NOT NULL,
    kind        TEXT    NOT NULL DEFAULT 'river',
    depth       INTEGER NOT NULL DEFAULT 20,
    updated_ts  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(loc, gx, gz)
);
CREATE INDEX IF NOT EXISTS idx_fish_water_mask_loc ON fish_water_mask(loc);

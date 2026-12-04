-- 临时活跃区：每条鱼在每个水域 1~3 个 4x4（8m 细格）小块，每 3 天按 (loc,fish_key,epoch) 重掷。
-- temp_weight 是区内临时倍率快照（默认 4）；cells_json 为 [][2]int 的 {gx,gz}。
-- deep 模式的鱼不参与（cells_json 为空、temp_weight=1）。
-- 默认开关为 0，保持既有判鱼统计不变；运行库显式开启后才生效。
CREATE TABLE IF NOT EXISTS fish_active_zone(
    loc         TEXT    NOT NULL,
    fish_key    TEXT    NOT NULL,
    mode        TEXT    NOT NULL DEFAULT '',
    temp_weight REAL    NOT NULL DEFAULT 1,
    cells_json  TEXT    NOT NULL DEFAULT '[]',
    epoch       INTEGER NOT NULL DEFAULT 0,
    reset_ts    INTEGER NOT NULL DEFAULT 0,
    updated_ts  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(loc, fish_key)
);
CREATE INDEX IF NOT EXISTS idx_fish_active_zone_loc ON fish_active_zone(loc);
CREATE INDEX IF NOT EXISTS idx_fish_active_zone_epoch ON fish_active_zone(epoch);

INSERT OR IGNORE INTO tunables(key,value,updated_by,updated_ts) VALUES
    ('fish_share_roll_enabled','0','migration00077',0),
    ('fish_active_zone_enabled','0','migration00077',0),
    ('fish_active_zone_boost','12','migration00077',0),
    ('fish_active_zone_weight_cap','199','migration00077',0),
    ('fish_active_zone_span','128','migration00077',0),
    ('fish_active_zone_salt','0','migration00077',0);

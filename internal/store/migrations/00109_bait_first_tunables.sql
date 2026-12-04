-- 饵优先发鱼参数：分母下限默认保留但开关关闭；路亚轮空间隔独立配置。
INSERT OR IGNORE INTO tunables(key,value,updated_by,updated_ts) VALUES
    ('bait_first_roll_enabled','0','migration00084',0),
    ('bait_first_denom_floor','124','migration00084',0),
    ('bait_first_denom_floor_enabled','0','migration00084',0),
    ('bait_first_lure_reroll_sec','2','migration00084',0);

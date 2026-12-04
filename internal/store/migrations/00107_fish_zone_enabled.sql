-- 每条鱼活跃区总开关：关掉后该鱼不参与活跃区排布；开启后按自己的模式随机/固定取区。
-- 兼容旧写入方：列默认 1 保持区域鱼历史行为；存量全域/深水鱼显式关掉，前端新写入会带明确值。
ALTER TABLE fish_paint ADD COLUMN zone_enabled INTEGER NOT NULL DEFAULT 1;
UPDATE fish_paint SET zone_enabled=0 WHERE mode<>'area';

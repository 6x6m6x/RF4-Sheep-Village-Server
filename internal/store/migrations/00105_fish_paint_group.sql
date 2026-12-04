-- 鱼群画笔分组：同一分组内的区域鱼共用涂色格与活跃区（一个"科"）。
-- group 为空表示独立鱼；side 记录当前活跃区方块边长（3/4/5），供后台展示与对账。
ALTER TABLE fish_paint ADD COLUMN group_name TEXT NOT NULL DEFAULT '';
ALTER TABLE fish_active_zone ADD COLUMN side INTEGER NOT NULL DEFAULT 3;

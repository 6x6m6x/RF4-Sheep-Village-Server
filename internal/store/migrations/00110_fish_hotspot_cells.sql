-- 热点区（原活跃区）手涂格：生态化发鱼后热点不再是自动方块，而是编辑器
-- 逐格涂出的格子。区域鱼只能涂在自己的活动区内，全域鱼可涂在任意已涂水域格；
-- 热点不得覆盖整块活动区。聚团强度仍取 fish_active_boost。
ALTER TABLE fish_paint ADD COLUMN zone_cells_json TEXT NOT NULL DEFAULT '';

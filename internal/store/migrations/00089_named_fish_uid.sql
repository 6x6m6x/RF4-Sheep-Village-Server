-- 明星居民（named_fish）补 UID：24/24 history.id 需要下发钓获玩家 UID。
-- 旧数据默认 0 表示未知，不影响既有展示。
ALTER TABLE named_fish ADD COLUMN uid INTEGER NOT NULL DEFAULT 0;

-- 空值保留旧版在途抛投的时间戳回执键，下一次新抛投才分配 ID。
ALTER TABLE fishing_state ADD COLUMN cast_id TEXT NOT NULL DEFAULT '';

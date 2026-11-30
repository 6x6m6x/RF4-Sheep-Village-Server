-- 命名鱼记录对应钓获时刻（与命名时刻 ts 区分），供 24/24 history.catched 使用。
ALTER TABLE named_fish ADD COLUMN catch_ts REAL NOT NULL DEFAULT 0;

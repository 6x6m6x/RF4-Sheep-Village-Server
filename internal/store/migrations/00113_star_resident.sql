-- 明星居民（公共鱼）状态机：把旧 named_fish 单表重建为两张表。
-- 手册 §4：star_resident 一条鱼一行（含 state 在池/被留下），
-- star_resident_catch 一条钓获一行（官方 24/24 history 的权威数据源）。
-- 旧 named_fish 只有命名结果、无独立历史，history 只能蹭 catch_log，而
-- catch_log 唯一键 (uid,source,catch_guid) 会吞掉同玩家二次钓同一条鱼的第二条。
CREATE TABLE IF NOT EXISTS star_resident(
    fish_id       TEXT PRIMARY KEY,
    species       TEXT NOT NULL,
    name          TEXT NOT NULL,
    owner         TEXT NOT NULL DEFAULT '',
    uid           INTEGER NOT NULL DEFAULT 0,
    place         TEXT NOT NULL DEFAULT '',
    grade         INTEGER NOT NULL DEFAULT 0,
    weight_g      INTEGER NOT NULL DEFAULT 0,
    length_m      REAL NOT NULL DEFAULT 0,
    catches       INTEGER NOT NULL DEFAULT 0,
    state         INTEGER NOT NULL DEFAULT 1,
    created_ts    REAL NOT NULL DEFAULT 0,
    updated_ts    REAL NOT NULL DEFAULT 0,
    last_catch_ts REAL NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS star_resident_catch(
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    fish_id    TEXT NOT NULL,
    uid        INTEGER NOT NULL DEFAULT 0,
    caught_ts  REAL NOT NULL DEFAULT 0,
    weight_g   INTEGER NOT NULL DEFAULT 0,
    length_m   REAL NOT NULL DEFAULT 0,
    bait       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_star_resident_pool ON star_resident(state, species, fish_id);
CREATE INDEX IF NOT EXISTS idx_star_resident_catch_fish ON star_resident_catch(fish_id, caught_ts, id);

-- 搬本体：旧行一律 state=1（在池），沿用命名时刻 ts / 钓获时刻 catch_ts。
INSERT INTO star_resident(fish_id,species,name,owner,uid,place,grade,weight_g,length_m,catches,state,created_ts,updated_ts,last_catch_ts)
SELECT fish_id, species, name, COALESCE(owner,''), COALESCE(uid,0), COALESCE(place,''),
       COALESCE(grade,0), COALESCE(weight_g,0), COALESCE(length_m,0),
       COALESCE(catches,0), 1, COALESCE(ts,0), COALESCE(ts,0), COALESCE(catch_ts,0)
FROM named_fish;

-- 还原 history：按 species + place（level key 与旧场景名 loc/lvl 两种口径都认），
-- 只取真实钓获 catch/keep，排除 admin_record_restore 虚拟纪录；明星鱼是公共鱼，
-- 不按 uid 约束，任何玩家的真实钓获都算。顺序交给索引与读取时排序。
INSERT INTO star_resident_catch(fish_id,uid,caught_ts,weight_g,length_m,bait)
SELECT nf.fish_id, COALESCE(cl.uid,0), CAST(cl.ts AS INTEGER),
       COALESCE(cl.weight_g,0), COALESCE(cl.length_m,0), COALESCE(cl.bait,'')
FROM named_fish nf
JOIN catch_log cl
  ON cl.fish_key = nf.species
 AND cl.source IN ('catch','keep')
 AND (cl.loc_level = nf.place
      OR (substr(nf.place,1,6)='level_' AND cl.loc_level LIKE
          'level_' || substr(nf.place,7,3) || '_%')
      OR (substr(cl.loc_level,1,6)='level_' AND nf.place LIKE
          'level_' || substr(cl.loc_level,7,3) || '_%'));

-- catches 取 MAX(旧计数, history 行数)，避免丢旧的放生计数。
UPDATE star_resident
SET catches = MAX(catches, (SELECT COUNT(*) FROM star_resident_catch c WHERE c.fish_id = star_resident.fish_id));

-- tunables 热更新默认值（手册 §9）。
INSERT OR IGNORE INTO tunables(key,value) VALUES('star_resident_recatch_chance','0.05');
INSERT OR IGNORE INTO tunables(key,value) VALUES('star_resident_growth_per_catch','0.12');

DROP TABLE named_fish;

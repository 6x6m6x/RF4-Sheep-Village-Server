-- 欢乐时光每日时长改为后台可配置（happy_hour_daily_minutes，默认 60 分钟）。
-- 旧表的 used_millis 写死 CHECK 0..3600000，配置超过 60 分钟时写库会失败；
-- 这里重建表并保留当天已消耗的额度，上限交给后台参数校验。
DROP TABLE IF EXISTS happy_hour_state_new;
CREATE TABLE happy_hour_state_new(
    uid INTEGER PRIMARY KEY,
    local_day TEXT NOT NULL,
    used_millis INTEGER NOT NULL DEFAULT 0 CHECK(used_millis >= 0),
    last_tick INTEGER NOT NULL,
    session_key TEXT NOT NULL DEFAULT '',
    active INTEGER NOT NULL DEFAULT 0 CHECK(active IN (0,1))
);
INSERT INTO happy_hour_state_new(uid,local_day,used_millis,last_tick,session_key,active)
    SELECT uid,local_day,used_millis,last_tick,session_key,active FROM happy_hour_state;
DROP TABLE happy_hour_state;
ALTER TABLE happy_hour_state_new RENAME TO happy_hour_state;
INSERT OR IGNORE INTO tunables(key,value) VALUES('happy_hour_daily_minutes','60');

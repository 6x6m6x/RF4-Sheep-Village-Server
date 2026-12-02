-- 比赛报名预算（玩家档案 307.f19）：客户端创建/编辑比赛面板据此显示
-- "报名费支出限额"，官服实包初始 5000（50 银币），报名后按门票递减。
-- 本地错填 profile.bank（测试服全 0）导致限额显示 0、无法用银币/金币报名。
-- 独立表记录每日Remaining，跨 local_day 自动重置为初始额度（默认 30000 = 300 银币）。
CREATE TABLE IF NOT EXISTS competition_budget(
    uid INTEGER PRIMARY KEY,
    local_day TEXT NOT NULL DEFAULT '',
    remaining INTEGER NOT NULL DEFAULT 30000
);

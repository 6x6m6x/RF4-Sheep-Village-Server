-- 比赛严格过滤（手册 §4.2）：给钓获记录补竿型/竿强力/钓组三类装备快照。
-- 00078 号已被 mail_templates 占用，故用 00101；三列都是新增列，默认 0 表示未知，
-- 不影响既有图鉴/统计/321 口径（它们不读这三列）。14/4 结算时从发鱼原竿写入。
ALTER TABLE catch_log ADD COLUMN rod_type INTEGER NOT NULL DEFAULT 0;
ALTER TABLE catch_log ADD COLUMN rod_power INTEGER NOT NULL DEFAULT 0;
ALTER TABLE catch_log ADD COLUMN rig_type INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_catch_log_equipment ON catch_log(uid, tackle_cat, rod_type, rod_power, rig_type);

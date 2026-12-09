-- 拟饵活动钩下标从 wire f1（fields_json[1]）迁到独立从表。
--
-- 旧实现把 f1 当活动钩下标写入，而客户端 LureSimple 对 lureType=4 会把
-- 同一个 f1 当收线下沉系数直取，导致连模拟器时收线不下沉。迁移后 f1
-- 只承载物理语义（1.0f，位模式 1065353216 = 0x3F800000），活动钩下标
-- 存到 lure_state，随 item 行事务提交、随 item 删除清理。
CREATE TABLE IF NOT EXISTS lure_state(
    guid           TEXT PRIMARY KEY,
    uid            INTEGER NOT NULL,
    active_ordinal INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_lure_state_uid ON lure_state(uid);

-- 只回填尚未有记录的拟饵：新代码已写入的行不被旧 f1 覆盖。
-- 钩下标是 0..几的小整数；被历史代码误写成浮点位模式（如 1.0f=1065353216、
-- 579.5f=1142496256）的值不可能是下标，一律归 0，避免把脏值 clamp 成 63。
INSERT OR IGNORE INTO lure_state(guid, uid, active_ordinal)
SELECT guid, uid,
       CASE WHEN json_valid(fields_json)
                 AND CAST(COALESCE(json_extract(fields_json, '$[1].v'), 0) AS INTEGER) BETWEEN 0 AND 63
            THEN CAST(json_extract(fields_json, '$[1].v') AS INTEGER)
            ELSE 0 END
FROM item
WHERE wire_class='ioombppcnlh';

-- f1 归还物理语义：把存量钩下标（或历史误写的 579.5）统一改为 1.0f。
UPDATE item
SET fields_json = json_set(fields_json, '$[1].v', 1065353216)
WHERE wire_class='ioombppcnlh'
  AND json_valid(fields_json)
  AND json_type(fields_json, '$[1].v') IN ('integer', 'real')
  AND json_extract(fields_json, '$[1].v') <> 1065353216;

-- item 删除 / 换主时同步清理或搬迁，避免孤儿行。
CREATE TRIGGER IF NOT EXISTS clear_deleted_lure_state AFTER DELETE ON item
BEGIN
    DELETE FROM lure_state WHERE guid=OLD.guid;
END;
CREATE TRIGGER IF NOT EXISTS move_lure_state_uid AFTER UPDATE OF uid ON item
WHEN NEW.uid<>OLD.uid
BEGIN
    UPDATE lure_state SET uid=NEW.uid WHERE guid=NEW.guid;
END;

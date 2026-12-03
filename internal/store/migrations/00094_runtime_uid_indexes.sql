-- 玩家删除按 JSON 内的 uid 清理网关凭据与待执行指令。
-- 用部分表达式索引把过滤下推到 SQLite，避免写事务里的全表扫描；
-- WHERE json_valid(...) 让索引跳过非法 JSON 行，迁移不会因坏数据失败。
CREATE INDEX IF NOT EXISTS idx_gw_token_userid
    ON gw_token(CAST(json_extract(info_json,'$.userid') AS INTEGER))
    WHERE json_valid(info_json);

CREATE INDEX IF NOT EXISTS idx_admin_queue_uid
    ON admin_queue(CAST(json_extract(payload,'$.uid') AS INTEGER))
    WHERE json_valid(payload);

-- 仅供登录拒绝提示查询，不参与凭据认证。随原凭据过期。
CREATE TABLE IF NOT EXISTS ban_login_notice (
    digest BLOB PRIMARY KEY,
    uid INTEGER NOT NULL,
    expires REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_ban_notice_uid ON ban_login_notice(uid);
CREATE INDEX IF NOT EXISTS idx_ban_notice_expires ON ban_login_notice(expires);

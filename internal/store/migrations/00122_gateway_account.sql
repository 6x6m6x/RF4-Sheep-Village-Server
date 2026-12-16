-- 玩家登录账号：由管理员在后台创建，与固定 UID 绑定，多账号各自独立存档。
-- password_sha1 存的是客户端上报的 SHA1(明文密码) 十六进制（小写）：
-- 4.0.25034 客户端只送 SHA1，服务端拿不到明文，无法再套 bcrypt。
--
-- 注意：这张表是「玩家登录身份」，与后台管理员表 admin_user 完全不同。
-- 玩家账号只用于游戏登录，不具备任何后台权限。
CREATE TABLE IF NOT EXISTS gw_account(
    userid        INTEGER PRIMARY KEY,
    username      TEXT    NOT NULL COLLATE NOCASE UNIQUE,
    password_sha1 TEXT    NOT NULL,
    created_ts    REAL    NOT NULL DEFAULT 0,
    -- 账号状态：active | disabled。disabled 的账号无法登录游戏。
    status        TEXT    NOT NULL DEFAULT 'active',
    note          TEXT    NOT NULL DEFAULT '',
    created_by    TEXT    NOT NULL DEFAULT '',
    updated_ts    REAL    NOT NULL DEFAULT 0
);

-- 管理员建号审计：谁在什么时候创建/改密/停用了哪个玩家账号。
CREATE TABLE IF NOT EXISTS gw_account_log(
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    userid   INTEGER NOT NULL DEFAULT 0,
    username TEXT    NOT NULL DEFAULT '',
    action   TEXT    NOT NULL,
    actor    TEXT    NOT NULL DEFAULT '',
    detail   TEXT    NOT NULL DEFAULT '',
    ts       REAL    NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_gw_account_log_user ON gw_account_log(userid, ts);

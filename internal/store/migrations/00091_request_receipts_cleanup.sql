-- 请求回执自动清理：request_receipts 按 created_at 分批删除需要索引，
-- 否则 56 万行以上会全表扫描、拖慢请求处理。
-- 幂等窗口只有 2 分钟（requestReceiptStaleAfter），保留 1 天足够。
CREATE INDEX IF NOT EXISTS idx_request_receipts_created_at
    ON request_receipts(created_at);

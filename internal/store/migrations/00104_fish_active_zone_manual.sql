-- 临时活跃区手动编辑标记：后台手动移动格子/改倍率后置 1。
-- 同一 3 天周期内的重掷（如画笔保存触发的全图重掷）必须保留手动位置与倍率，
-- 只有 epoch 变化（自然到期）或用户主动「重掷活跃区」时才重新生成并归零。
ALTER TABLE fish_active_zone ADD COLUMN manual INTEGER NOT NULL DEFAULT 0;

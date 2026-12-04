-- 为已存在的画笔权重补默认热点分档；运行期仍会按同样规则兜底缺行。
INSERT OR IGNORE INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
SELECT loc,fish_key,
       CASE
           WHEN weight <= 5 THEN 3
           WHEN weight <= 12 THEN 6
           ELSE 12
       END,
       CASE
           WHEN weight <= 5 THEN 1
           WHEN weight <= 12 THEN 2
           ELSE 4
       END,
       'fish_config_all_20261202_tier3_6_12',0
  FROM brush_weight_preset
 WHERE weight > 0;

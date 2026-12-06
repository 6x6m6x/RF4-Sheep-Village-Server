-- 比赛成绩确认标记（手册 §7）：6/8 在比赛结束后是"确认成绩"，只标记本成员
-- confirmed=1，绝不删成员行（否则成绩单参与者缺失）。默认 0=未确认。
ALTER TABLE competition_member ADD COLUMN confirmed INTEGER NOT NULL DEFAULT 0;

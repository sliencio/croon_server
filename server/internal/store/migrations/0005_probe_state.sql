-- 时长探测改为后台任务：0 = 待探测，1 = 已成功，2 = 无需/失败

ALTER TABLE tracks ADD COLUMN probe_state INTEGER NOT NULL DEFAULT 0;

-- 使用超级用户连接本地共享 PostgreSQL 的 postgres 数据库后执行。
-- 可重复执行；数据库由 make db-init 创建，因为 CREATE DATABASE 不能在 DO 块中执行。

DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'long_gateway') THEN
    CREATE ROLE long_gateway LOGIN PASSWORD 'long_gateway';
  END IF;
END
$$;

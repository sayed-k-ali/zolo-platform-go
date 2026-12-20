CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_sync_jobs_tenant_status ON sync_jobs (tenant_id, status);

ALTER TABLE sync_jobs ADD COLUMN IF NOT EXISTS erp_reference TEXT;

ALTER TABLE sync_jobs ALTER COLUMN erp_reference SET DEFAULT 'PROCESSED';

UPDATE sync_jobs 
SET erp_reference = COALESCE('ERP-' || SUBSTRING(id::text, 1, 8), 'LEGACY_SYNCED')
WHERE erp_reference IS NULL;

ALTER TABLE sync_jobs 
ADD CONSTRAINT check_erp_reference_not_null 
CHECK (erp_reference IS NOT NULL) NOT VALID;

ALTER TABLE sync_jobs VALIDATE CONSTRAINT check_erp_reference_not_null;

ALTER TABLE sync_jobs ALTER COLUMN erp_reference SET NOT NULL;
ALTER TABLE sync_jobs DROP CONSTRAINT check_erp_reference_not_null;

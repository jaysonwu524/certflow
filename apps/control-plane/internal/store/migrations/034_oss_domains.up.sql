ALTER TABLE edge_plans
 ADD COLUMN region text NOT NULL DEFAULT '',
 ADD COLUMN bucket text NOT NULL DEFAULT '',
 DROP CONSTRAINT edge_plans_product_check,
 ADD CONSTRAINT edge_plans_product_check CHECK (product IN ('cdn','dcdn','oss')),
 ADD CONSTRAINT edge_plans_location_check CHECK (
  (product <> 'oss' AND region = '' AND bucket = '') OR
  (product = 'oss' AND region ~ '^[a-z]{2}-[a-z0-9][a-z0-9-]{0,45}[a-z0-9]$'
   AND bucket ~ '^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$')
 );

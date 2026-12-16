-- Keep the start of reliable activation coverage, even on idle installations.
CREATE TABLE operations_activation_start (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 started_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO operations_activation_start DEFAULT VALUES;

ALTER TABLE operations_delivery ADD COLUMN public_verified_at timestamptz;
CREATE INDEX operations_activation_owner ON operations_delivery(owner_id,issued_at);
CREATE TABLE operations_renewal_only (
 owner_id uuid PRIMARY KEY,
 first_seen timestamptz NOT NULL
);

-- Keep positive TLS evidence for the exact version after live bindings change.
CREATE FUNCTION operations_public_evidence() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 v uuid;
 t uuid;
 k text;
 at_time timestamptz;
BEGIN
 IF TG_TABLE_NAME='site_deployment_results' THEN
   v:=NEW.certificate_version_id; t:=NEW.target_id; k:='alb'; at_time:=NEW.deployed_at;
 ELSIF TG_TABLE_NAME='site_checks' THEN
   v:=NEW.version_id; t:=NEW.target_id; k:='alb'; at_time:=NEW.completed_at;
 ELSIF TG_TABLE_NAME='edge_plans' THEN
   v:=NEW.version_id; t:=NEW.id; k:=NEW.product; at_time:=NEW.checked_at;
 ELSE
   v:=NEW.version_id; t:=NEW.id; k:='1panel'; at_time:=NEW.verified_at;
 END IF;
 UPDATE operations_delivery SET public_verified_at=at_time
 WHERE version_id=v AND target_id=t AND product=k AND issued_at<=at_time
 AND (public_verified_at IS NULL OR public_verified_at<delivered_at)
 AND (delivered_at IS NULL OR delivered_at<=at_time);
 RETURN NEW;
EXCEPTION WHEN OTHERS THEN
 RAISE WARNING 'Operations verification evidence unavailable (%)', SQLSTATE;
 RETURN NEW;
END;
$$;
CREATE TRIGGER operations_alb_tls AFTER INSERT OR UPDATE ON site_deployment_results
 FOR EACH ROW WHEN (NEW.verification='verified') EXECUTE FUNCTION operations_public_evidence();
CREATE TRIGGER operations_check_tls AFTER UPDATE OF completed_at ON site_checks
 FOR EACH ROW WHEN (NOT NEW.superseded AND NEW.report->'public'->>'status'='verified')
 EXECUTE FUNCTION operations_public_evidence();
CREATE TRIGGER operations_edge_tls AFTER UPDATE OF state ON edge_plans
 FOR EACH ROW WHEN (NEW.state='active' AND NEW.sample->>'status'='verified')
 EXECUTE FUNCTION operations_public_evidence();
CREATE TRIGGER operations_panel_tls AFTER UPDATE OF state ON panel_plans
 FOR EACH ROW WHEN (NEW.state IN ('verified','acknowledged') AND NEW.delivery->>'action'='renew'
 AND NEW.delivery->'samples' @> '[{"public":{"status":"verified"}}]'::jsonb)
 EXECUTE FUNCTION operations_public_evidence();

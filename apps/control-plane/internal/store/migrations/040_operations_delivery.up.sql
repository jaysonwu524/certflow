-- A version has one opportunity per automatic destination. Never infer a
-- historical destination set from today's bindings.
CREATE TABLE operations_delivery (
    version_id uuid NOT NULL,
    owner_id uuid NOT NULL,
    product text NOT NULL,
    target_id uuid NOT NULL,
    issued_at timestamptz NOT NULL,
    delivered_at timestamptz,
    manual boolean NOT NULL DEFAULT false,
    PRIMARY KEY(version_id, product, target_id)
);
CREATE INDEX operations_delivery_period ON operations_delivery(issued_at);

CREATE FUNCTION operations_capture_targets() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owner uuid;
    source text;
BEGIN
    SELECT c.owner_user_id, e.kind INTO owner,source
    FROM certificates c JOIN operations_accounts u ON u.id=c.owner_user_id
    JOIN workflow_executions e ON e.id=NEW.issued_by_execution_id AND e.certificate_id=c.id
    WHERE c.id=NEW.certificate_id AND e.kind IN ('issue','renew');
    IF NOT FOUND THEN RETURN NEW; END IF;

    INSERT INTO operations_delivery(version_id,owner_id,product,target_id,issued_at)
    SELECT NEW.id,owner,'alb',t.id,NEW.created_at
    FROM certificate_site_links l JOIN deployment_targets t ON t.id=l.deployment_target_id
    WHERE l.certificate_id=NEW.certificate_id AND l.owner_user_id=owner AND l.auto_deploy
      AND t.status<>'disabled' AND t.deleted_at IS NULL
    UNION ALL
    SELECT NEW.id,owner,p.product,p.id,NEW.created_at FROM edge_plans p
    WHERE p.certificate_id=NEW.certificate_id AND p.owner_id=owner
      AND p.follow AND p.state NOT IN ('preview','cancelled')
    UNION ALL
    SELECT NEW.id,owner,'1panel',p.id,NEW.created_at FROM panel_plans p
    WHERE source='renew' AND p.certificate_id=NEW.certificate_id AND p.following
    ON CONFLICT DO NOTHING;
    RETURN NEW;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'Operations target snapshot unavailable (%)', SQLSTATE;
    RETURN NEW;
END;
$$;
CREATE TRIGGER operations_capture_targets AFTER INSERT ON certificate_versions
FOR EACH ROW WHEN (NEW.issued_by_execution_id IS NOT NULL) EXECUTE FUNCTION operations_capture_targets();

-- Keep the first matching receipt. Later inspections, manual checks and
-- repeated callbacks cannot move the delivery time or change the attribution.
CREATE FUNCTION operations_record_delivery() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    destination uuid;
    version uuid;
    kind text;
    assisted boolean := false;
    receipt timestamptz;
BEGIN
    IF TG_TABLE_NAME='jobs' THEN
        SELECT r.target_id,r.certificate_version_id,r.deployed_at INTO destination,version,receipt
        FROM site_deployment_results r JOIN certificate_versions v ON v.id=r.certificate_version_id
        WHERE r.target_id=(NEW.payload->>'deployment_target_id')::uuid
          AND v.certificate_id=(NEW.payload->>'certificate_id')::uuid
          AND (NEW.payload->>'certificate_version_id' IS NULL OR r.certificate_version_id::text=NEW.payload->>'certificate_version_id')
          AND r.deployed_at>=NEW.created_at;
        IF NOT FOUND THEN RETURN NEW; END IF;
        kind := 'alb';
        assisted := NEW.idempotency_key LIKE 'sync:%' OR NEW.idempotency_key LIKE 'manual:%'
            OR EXISTS (SELECT FROM automation_runs WHERE id=NEW.automation_run_id AND trigger_type='manual');
    ELSIF TG_TABLE_NAME='edge_plans' THEN
        destination := NEW.id;
        version := NEW.version_id;
        kind := NEW.product;
        receipt := NEW.checked_at;
    ELSE
        destination := NEW.id;
        version := NEW.version_id;
        kind := '1panel';
        receipt := NEW.verified_at;
    END IF;
    UPDATE operations_delivery SET delivered_at=receipt, manual=assisted
    WHERE version_id=version AND product=kind AND target_id=destination
      AND delivered_at IS NULL AND issued_at<=receipt;
    RETURN NEW;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'Operations delivery receipt unavailable (%)', SQLSTATE;
    RETURN NEW;
END;
$$;
CREATE TRIGGER operations_alb AFTER UPDATE OF status ON jobs FOR EACH ROW
WHEN (NEW.kind='deploy' AND NEW.status='succeeded' AND OLD.status IS DISTINCT FROM NEW.status
      AND NEW.payload->>'trigger' IS DISTINCT FROM 'inspection')
EXECUTE FUNCTION operations_record_delivery();
CREATE TRIGGER operations_edge AFTER UPDATE OF state ON edge_plans FOR EACH ROW
WHEN (NEW.state='active' AND NEW.checked_at IS NOT NULL AND OLD.state<>'active')
EXECUTE FUNCTION operations_record_delivery();
CREATE TRIGGER operations_panel AFTER UPDATE OF state ON panel_plans FOR EACH ROW
WHEN (NEW.state IN ('verified','acknowledged') AND NEW.verified_at IS NOT NULL
      AND NEW.delivery->>'action'='renew' AND NEW.delivery->>'result'='applied')
EXECUTE FUNCTION operations_record_delivery();

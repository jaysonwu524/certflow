-- Retain the first observed pause and removal before a successful receipt.
-- An interruption is context, never a reason to shrink the denominator.
ALTER TABLE operations_delivery ADD COLUMN paused_at timestamptz,
 ADD COLUMN detached_at timestamptz;
CREATE INDEX operations_waiting_target ON operations_delivery(product,target_id)
 WHERE delivered_at IS NULL AND detached_at IS NULL;

CREATE FUNCTION operations_interruption() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    site uuid;
    cert uuid;
    kind text;
    paused boolean := false;
BEGIN
    IF TG_TABLE_NAME='panel_plans' THEN
        site:=NEW.id;
        cert:=NEW.certificate_id;
        kind:='1panel';
        paused:=NEW.state='paused';
    ELSIF TG_TABLE_NAME='edge_plans' THEN
        site:=NEW.id;
        cert:=NEW.certificate_id;
        kind:=NEW.product;
    ELSE
        kind:='alb';
        IF TG_TABLE_NAME='site_sync_pauses' THEN
            site:=NEW.deployment_target_id;
            cert:=NEW.certificate_id;
            paused:=true;
        ELSIF TG_TABLE_NAME='certificate_deployments' THEN
            site:=OLD.deployment_target_id;
            cert:=OLD.certificate_id;
        ELSE
            site:=OLD.deployment_target_id;
            SELECT certificate_id INTO cert FROM automation_tasks WHERE id=OLD.automation_task_id;
        END IF;
        IF NOT paused AND EXISTS (SELECT FROM certificate_site_links
            WHERE deployment_target_id=site AND certificate_id=cert) THEN
            RETURN NULL;
        END IF;
    END IF;
    UPDATE operations_delivery d
    SET paused_at=CASE WHEN paused THEN coalesce(paused_at,now()) ELSE paused_at END,
        detached_at=CASE WHEN NOT paused THEN now() END
    FROM certificate_versions v
    WHERE d.version_id=v.id AND v.certificate_id=cert AND d.product=kind AND d.target_id=site
      AND d.delivered_at IS NULL AND d.detached_at IS NULL AND d.issued_at<=now();
    RETURN NULL;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'Operations interruption unavailable (%)', SQLSTATE;
    RETURN NULL;
END;
$$;

CREATE TRIGGER operations_pause AFTER INSERT ON site_sync_pauses
 FOR EACH ROW EXECUTE FUNCTION operations_interruption();
-- Resolve the final set of policy sources after the transaction, so replacing
-- the same binding in a legacy policy is not counted as a removal.
CREATE CONSTRAINT TRIGGER operations_detach AFTER DELETE OR UPDATE OF enabled ON certificate_deployments
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (OLD.enabled)
 EXECUTE FUNCTION operations_interruption();
CREATE CONSTRAINT TRIGGER operations_remove_target AFTER DELETE ON automation_task_targets
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (OLD.enabled)
 EXECUTE FUNCTION operations_interruption();
CREATE TRIGGER operations_cancel_edge AFTER UPDATE OF state ON edge_plans
 FOR EACH ROW WHEN (NEW.state='cancelled' AND NEW.state<>OLD.state)
 EXECUTE FUNCTION operations_interruption();
CREATE TRIGGER operations_stop_panel AFTER UPDATE OF state ON panel_plans
 FOR EACH ROW WHEN (NEW.state IN ('paused','stopped') AND NEW.state<>OLD.state)
 EXECUTE FUNCTION operations_interruption();

-- Keep deduplication independent of the retention window of the inbox.
CREATE TABLE certificate_expiry_alerts (
    version_id uuid NOT NULL REFERENCES certificate_versions(id),
    threshold_days smallint NOT NULL CHECK (threshold_days IN (30,15,7,3,1,0)),
    sent_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (version_id, threshold_days)
);

CREATE TABLE certificate_incidents (
    certificate_id uuid NOT NULL REFERENCES certificates(id),
    operation text NOT NULL,
    target_key text NOT NULL DEFAULT '',
    opened_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (certificate_id, operation, target_key)
);

-- A retry is still in progress. Announce the terminal failure once and
-- resolve it only after the same operation succeeds for the same site.
CREATE FUNCTION certflow_lifecycle_incident() RETURNS trigger AS $$
DECLARE
    cert certificates%ROWTYPE;
    site_key text := COALESCE(NEW.payload->>'deployment_target_id','');
    site_name text;
    operation_name text := NEW.kind;
    outcome text;
BEGIN
    SELECT * INTO cert FROM certificates WHERE id=(NEW.payload->>'certificate_id')::uuid AND deleted_at IS NULL;
    IF NOT FOUND OR cert.owner_user_id IS NULL THEN RETURN NEW; END IF;
    IF NEW.kind='deploy' THEN
        SELECT name INTO site_name FROM deployment_targets WHERE id=site_key::uuid;
        IF NOT EXISTS (SELECT 1 FROM certificate_site_links l WHERE l.certificate_id=cert.id
                        AND l.deployment_target_id=site_key::uuid) THEN RETURN NEW; END IF;
        IF COALESCE(NEW.payload->>'certificate_version_id',
           (SELECT certificate_version_id::text FROM automation_runs WHERE id=NEW.automation_run_id),
           cert.current_certificate_version_id::text) IS DISTINCT FROM cert.current_certificate_version_id::text
           THEN RETURN NEW; END IF;
    END IF;
    IF NEW.kind='issue' THEN operation_name:='renew'; END IF;
    IF NEW.status='failed' THEN
        IF NEW.kind='issue' THEN RETURN NEW; END IF;
        INSERT INTO certificate_incidents(certificate_id, operation, target_key)
        VALUES(cert.id, operation_name, site_key) ON CONFLICT DO NOTHING;
        IF NOT FOUND THEN RETURN NEW; END IF;
        outcome := 'failed';
    ELSE
        DELETE FROM certificate_incidents WHERE certificate_id=cert.id AND operation=operation_name AND target_key=site_key;
        IF NOT FOUND THEN RETURN NEW; END IF;
        outcome := 'recovered';
    END IF;
    PERFORM certflow_emit_realtime_event(cert.owner_user_id,'certificate.incident','certificate',cert.id,outcome,
        jsonb_build_object('certificateId',cert.id,'name',cert.name,'kind',operation_name,
        'site',COALESCE(site_name,''),'targetId',site_key,'status',outcome));
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER certflow_lifecycle_job_trigger AFTER UPDATE OF status ON jobs
FOR EACH ROW WHEN (NEW.status IN ('succeeded','failed') AND OLD.status IS DISTINCT FROM NEW.status
                    AND NEW.kind IN ('deploy','renew','issue'))
EXECUTE FUNCTION certflow_lifecycle_incident();

-- A failed or cancelled renewal restores the old issued status. It did
-- not issue a certificate. Only notify on an actual version change.
CREATE OR REPLACE FUNCTION certflow_realtime_certificate_change() RETURNS trigger AS $$
DECLARE
    metadata jsonb := jsonb_build_object('certificateId',NEW.id,'name',NEW.name,'status',NEW.status);
BEGIN
    IF TG_OP='UPDATE' THEN
        IF OLD.current_certificate_version_id IS NOT DISTINCT FROM NEW.current_certificate_version_id THEN
            IF OLD.status IS NOT DISTINCT FROM NEW.status OR (OLD.status='renewing' AND NEW.status='issued')
                THEN RETURN NEW; END IF;
        ELSIF OLD.status='renewing' AND NEW.status='issued' THEN
            metadata := metadata || jsonb_build_object('kind','renew');
        END IF;
    END IF;
    PERFORM certflow_emit_realtime_event(NEW.owner_user_id,'certificate.status','certificate',NEW.id,NEW.status,metadata);
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Routine reconciliation is visible in the execution log. Only actionable
-- transitions should become notifications for these background checks.
DROP TRIGGER certflow_realtime_execution_trigger ON workflow_executions;
CREATE FUNCTION certflow_report_execution(p_job uuid, p_status text) RETURNS boolean AS $$
    SELECT NOT EXISTS (SELECT 1 FROM jobs j LEFT JOIN automation_runs a ON a.id=j.automation_run_id
        WHERE j.id=p_job AND (
            j.kind='renew' OR j.payload->>'trigger'='inspection'
            OR (j.kind='deploy' AND (a.trigger_type='scheduler' OR p_status='failed'))
        ));
$$ LANGUAGE sql STABLE;
CREATE TRIGGER certflow_realtime_execution_trigger AFTER INSERT OR UPDATE OF status ON workflow_executions
FOR EACH ROW WHEN (certflow_report_execution(NEW.job_id, NEW.status))
EXECUTE FUNCTION certflow_realtime_execution_change();

CREATE VIEW certificate_site_health AS
SELECT l.id AS link_id, l.task_id, t.name AS target_name, COALESCE(t.config->>'hostname','') AS hostname,
    l.deployment_target_id, l.certificate_id, l.owner_user_id, l.auto_deploy, c.name AS certificate_name,
    v.not_after, installed.not_after AS installed_until,
    CASE WHEN j.status IN ('queued','running','failed') THEN j.status
         WHEN installed.id=v.id THEN 'succeeded' ELSE 'pending' END AS sync_status,
    CASE WHEN installed.id=v.id AND r.hostname=COALESCE(t.config->>'hostname','') THEN r.verification ELSE '' END AS verification,
    CASE WHEN installed.id=v.id AND r.hostname=COALESCE(t.config->>'hostname','') THEN r.checked_at END AS checked_at,
    CASE WHEN installed.id IS NOT NULL THEN COALESCE(r.deployed_at,d.last_deployed_at) END AS deployed_at,
    COALESCE(e.error_code,'') AS error_code, COALESCE(e.error_message,'') AS error_message,
    COALESCE(installed.sha256_fingerprint,d.last_deployed_fingerprint,'') AS fingerprint
FROM certificate_site_links l
JOIN deployment_targets t ON t.id=l.deployment_target_id
JOIN certificates c ON c.id=l.certificate_id AND c.deleted_at IS NULL
LEFT JOIN certificate_versions v ON v.id=c.current_certificate_version_id
LEFT JOIN certificate_deployments d ON d.id=l.id AND d.enabled
LEFT JOIN site_deployment_results r ON r.target_id=t.id
LEFT JOIN certificate_versions installed ON installed.id=COALESCE(r.certificate_version_id,d.last_deployed_version_id)
    AND installed.certificate_id=c.id
LEFT JOIN LATERAL (
    SELECT job.id,job.status FROM jobs job LEFT JOIN automation_runs a ON a.id=job.automation_run_id
    WHERE job.kind='deploy' AND job.payload->>'certificate_id'=l.certificate_id::text
    AND job.payload->>'deployment_target_id'=t.id::text
    AND COALESCE(job.payload->>'certificate_version_id',a.certificate_version_id::text,v.id::text)=v.id::text
    ORDER BY job.created_at DESC LIMIT 1
) j ON true
LEFT JOIN LATERAL (SELECT error_code,error_message FROM workflow_executions WHERE job_id=j.id ORDER BY started_at DESC LIMIT 1) e ON true;

CREATE VIEW site_health AS
SELECT DISTINCT ON (deployment_target_id) * FROM certificate_site_health
ORDER BY deployment_target_id,auto_deploy DESC,task_id NULLS FIRST,certificate_id;

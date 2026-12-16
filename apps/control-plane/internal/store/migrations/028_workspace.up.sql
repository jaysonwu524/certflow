-- Keep the policy and listener reservation while a site is paused.
CREATE TABLE site_sync_pauses (
    certificate_id uuid NOT NULL REFERENCES certificates(id),
    deployment_target_id uuid NOT NULL REFERENCES deployment_targets(id),
    paused_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(certificate_id,deployment_target_id)
);

CREATE OR REPLACE VIEW certificate_site_links AS
SELECT l.certificate_id,l.deployment_target_id,l.id,l.owner_user_id,
       l.auto_deploy AND p.certificate_id IS NULL AS auto_deploy,l.task_id
FROM (
    SELECT certificate_id,deployment_target_id,id,owner_user_id,auto_deploy,NULL::uuid AS task_id
    FROM certificate_deployments WHERE enabled
    UNION ALL
    SELECT a.certificate_id,t.deployment_target_id,a.id,a.owner_user_id,true,a.id
    FROM automation_tasks a JOIN automation_task_targets t ON t.automation_task_id=a.id
    WHERE a.deleted_at IS NULL AND a.action_type='deploy_alb' AND a.enabled AND t.enabled
) l LEFT JOIN site_sync_pauses p USING (certificate_id,deployment_target_id);

CREATE TABLE certificate_requests (
    owner_id uuid NOT NULL REFERENCES users(id),
    request_id text NOT NULL,
    digest bytea NOT NULL,
    certificate_id uuid NOT NULL REFERENCES certificates(id) DEFERRABLE INITIALLY DEFERRED,
    PRIMARY KEY(owner_id,request_id)
);

-- ACME reads and verification writes already rely on this field, omitted by 025.
ALTER TABLE acme_accounts ADD COLUMN IF NOT EXISTS last_error_code text;

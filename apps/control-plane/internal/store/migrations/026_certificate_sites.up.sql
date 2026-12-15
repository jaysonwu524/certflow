-- Keep legacy direct bindings and automation policies intact.
CREATE VIEW certificate_site_links AS
SELECT certificate_id, deployment_target_id, id, owner_user_id, auto_deploy, NULL::uuid AS task_id
FROM certificate_deployments WHERE enabled
UNION ALL
SELECT a.certificate_id, t.deployment_target_id, a.id, a.owner_user_id, true, a.id
FROM automation_tasks a JOIN automation_task_targets t ON t.automation_task_id = a.id
WHERE a.deleted_at IS NULL AND a.action_type = 'deploy_alb' AND a.enabled AND t.enabled;

CREATE TABLE site_deployment_results (
    target_id uuid PRIMARY KEY REFERENCES deployment_targets(id),
    certificate_version_id uuid NOT NULL REFERENCES certificate_versions(id),
    deployed_at timestamptz NOT NULL DEFAULT now(),
    hostname text NOT NULL,
    verification text NOT NULL,
    checked_at timestamptz
);
CREATE INDEX jobs_site_status_idx ON jobs ((payload->>'certificate_id'), (payload->>'deployment_target_id'), created_at DESC) WHERE kind='deploy';

-- Distinguish built-in renewal settings from independent operator policies.
ALTER TABLE automation_tasks ADD COLUMN lifecycle_managed boolean NOT NULL DEFAULT false;
CREATE INDEX deployment_targets_listener_idx ON deployment_targets ((config->>'listener_id')) WHERE deleted_at IS NULL;

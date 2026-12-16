-- Operational aggregates are local to this installation. Historical samples
-- carry counts only, never hostnames, keys, credential IDs or user profiles.
CREATE TABLE operations_exclusions (
    owner_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
);

CREATE VIEW operations_accounts AS
SELECT id, created_at, last_login_at FROM users u
WHERE role='user' AND status='active' AND deleted_at IS NULL
AND NOT EXISTS (SELECT FROM operations_exclusions x WHERE x.owner_id=u.id);

CREATE VIEW operations_certificates AS
SELECT c.id,c.owner_user_id AS owner_id,v.id AS version_id,v.not_after,c.renew_before_days,
    v.revoked_at IS NULL AND now() BETWEEN v.not_before AND v.not_after AS valid,
    c.validation_mode='auto' AND EXISTS (
        SELECT FROM automation_tasks a WHERE a.certificate_id=c.id AND a.owner_user_id=c.owner_user_id
        AND a.action_type='renew_certificate' AND a.enabled AND a.deleted_at IS NULL
    ) AS renew
FROM certificates c JOIN operations_accounts u ON u.id=c.owner_user_id
JOIN certificate_versions v ON v.id=c.current_certificate_version_id AND v.certificate_id=c.id
WHERE c.deleted_at IS NULL AND c.status NOT IN ('disabled','revoked');

-- Each automatic binding appears once even when direct and legacy policies coexist.
CREATE VIEW operations_targets AS
SELECT DISTINCT c.owner_id,c.id AS certificate_id,'alb'::text AS product,t.id AS target_id,
    t.config->>'hostname' AS host,coalesce(r.certificate_version_id=c.version_id,false) AS aligned
FROM operations_certificates c
JOIN certificate_site_links l ON l.certificate_id=c.id AND l.auto_deploy AND l.owner_user_id=c.owner_id
JOIN deployment_targets t ON t.id=l.deployment_target_id AND t.deleted_at IS NULL AND t.status<>'disabled'
LEFT JOIN site_deployment_results r ON r.target_id=t.id
WHERE c.renew AND c.valid
UNION ALL
SELECT c.owner_id,c.id,e.product,e.id,e.hostname,e.version_id=c.version_id AND e.state='active'
FROM operations_certificates c JOIN edge_plans e ON e.certificate_id=c.id AND e.owner_id=c.owner_id
WHERE c.renew AND c.valid AND e.follow AND e.state NOT IN ('preview','cancelled')
UNION ALL
SELECT c.owner_id,c.id,'1panel',p.id,p.scope->'site'->>'primaryDomain',
    p.version_id=c.version_id AND p.state='acknowledged' AND p.verified_at IS NOT NULL
FROM operations_certificates c JOIN panel_plans p ON p.certificate_id=c.id
WHERE c.renew AND c.valid AND p.following;

CREATE VIEW operations_usage AS
SELECT owner_id,count(*) AS targets,
    count(DISTINCT nullif(lower(rtrim(host,'.')),'')) FILTER (WHERE host NOT LIKE '%*%') AS sites,
    count(*) FILTER (WHERE coalesce(host,'')='' OR host LIKE '%*%') AS unmapped
FROM operations_targets GROUP BY owner_id;

CREATE TABLE operations_days (
    day date PRIMARY KEY,
    sampled_at timestamptz NOT NULL,
    definition smallint NOT NULL DEFAULT 1
);
CREATE TABLE operations_daily (
    day date NOT NULL REFERENCES operations_days(day) ON DELETE CASCADE,
    owner_id uuid NOT NULL,
    targets integer NOT NULL,
    sites integer NOT NULL,
    unmapped integer NOT NULL,
    PRIMARY KEY(day,owner_id)
);
CREATE INDEX operations_by_owner ON operations_daily(owner_id,day);

-- A missed scheduler run must still have a denominator. Keep the first
-- observation in the renewal window even after a version change or pause.
CREATE TABLE operations_due (
    version_id uuid PRIMARY KEY,
    certificate_id uuid NOT NULL,
    owner_id uuid NOT NULL,
    observed_at timestamptz NOT NULL,
    due_at timestamptz NOT NULL
);
CREATE INDEX operations_by_due ON operations_due(due_at);
CREATE INDEX operations_scheduled_runs ON automation_runs(created_at) WHERE trigger_type='scheduler';

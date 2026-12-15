WITH visible AS (
  SELECT c.id,c.name,c.owner_user_id,c.current_certificate_version_id,c.status,c.created_at,c.key_algorithm,c.validation_mode,
         c.renew_before_days,c.last_error_code,c.last_error,v.not_before,v.not_after,v.revoked_at,
         ARRAY(SELECT d.domain FROM certificate_domains d WHERE d.certificate_id=c.id ORDER BY d.position) AS domains,
         EXISTS(SELECT 1 FROM jobs j WHERE j.kind IN ('issue','renew') AND j.status='waiting_user'
                AND j.payload->>'certificate_id'=c.id::text) AS waiting
  FROM certificates c
  LEFT JOIN certificate_versions v ON v.id=c.current_certificate_version_id
  WHERE c.deleted_at IS NULL AND (NULLIF($1,'') IS NULL OR c.owner_user_id=NULLIF($1,'')::uuid)
), sites AS (
  -- A direct binding and a legacy task can refer to the same site.
  SELECT DISTINCT ON (h.certificate_id,h.deployment_target_id)
         h.certificate_id,h.deployment_target_id AS id,h.target_name AS name,h.hostname,
         t.config->>'region_id' AS region,t.config->>'listener_id' AS listener,
         bool_or(h.task_id IS NOT NULL) OVER target AS advanced,
         bool_or(h.task_id IS NULL) OVER target AS direct,
         EXISTS(SELECT 1 FROM site_sync_pauses p WHERE p.certificate_id=h.certificate_id AND p.deployment_target_id=h.deployment_target_id) AS paused,
         h.auto_deploy AS "autoDeploy",h.sync_status AS "syncStatus",CASE WHEN p.mode IS NULL THEN h.verification
          WHEN q.completed_at<now()-interval '12 hours' THEN 'stale'
          WHEN q.report IS NULL THEN 'unconfigured'
          WHEN q.report->>'binding'='mismatch' THEN 'mismatch'
          WHEN q.report#>>'{origin,status}'<>'verified' THEN q.report#>>'{origin,status}'
          WHEN q.report->>'binding'<>'verified' THEN 'unavailable'
          ELSE q.report#>>'{public,status}' END AS verification,
         CASE WHEN p.mode IS NOT NULL THEN jsonb_build_object(
           'mode',p.mode,'next',p.next_check,'checked',q.completed_at,'report',q.report,
           'expired',q.completed_at<now()-interval '12 hours',
           'pending',EXISTS(SELECT FROM site_checks a WHERE a.certificate_id=c.id AND a.target_id=t.id AND a.completed_at IS NULL)
         ) END AS "check",
         h.deployed_at AS "deployedAt",h.checked_at AS "checkedAt",h.installed_until AS "installedUntil",
         h.error_code AS "errorCode",h.error_message AS "lastError"
  FROM certificate_site_health h
  JOIN visible c ON c.id=h.certificate_id AND c.owner_user_id=h.owner_user_id
  JOIN deployment_targets t ON t.id=h.deployment_target_id AND t.owner_user_id=c.owner_user_id AND t.deleted_at IS NULL
  LEFT JOIN site_check_plans p ON p.certificate_id=c.id AND p.target_id=t.id
  LEFT JOIN LATERAL (
    SELECT report,completed_at FROM site_checks q WHERE q.certificate_id=c.id AND q.target_id=t.id
    AND q.version_id=c.current_certificate_version_id AND q.config_version=t.config_version
    AND q.revision=p.revision AND q.completed_at IS NOT NULL AND NOT q.superseded
    ORDER BY q.id DESC LIMIT 1
  ) q ON true
  WINDOW target AS (PARTITION BY h.certificate_id,h.deployment_target_id)
  ORDER BY h.certificate_id,h.deployment_target_id,h.auto_deploy DESC,h.task_id NULLS FIRST
), site_summary AS (
  SELECT certificate_id,bool_or("syncStatus"='failed' OR verification IN ('mismatch','unavailable','invalid','partial','incomplete','stale')) AS failed,
         bool_or(strpos(lower(name),lower($2))>0 OR strpos(lower(hostname),lower($2))>0) AS matched
  FROM sites GROUP BY certificate_id
), matches AS (
  SELECT c.id,c.created_at,i.id AS incident,

         c.status IN ('failed','expired','revoked') OR c.waiting OR c.revoked_at IS NOT NULL
           OR COALESCE(c.not_after<=now(),false) OR COALESCE(c.last_error,'')<>''
           OR i.id IS NOT NULL OR COALESCE(s.failed,false) AS attention,
         COALESCE(c.not_after>now() AND c.not_after<=now()+interval '30 days'
           AND c.revoked_at IS NULL AND c.status NOT IN ('revoked','disabled','expired'),false) AS expiring
  FROM visible c LEFT JOIN site_summary s ON s.certificate_id=c.id
  LEFT JOIN LATERAL (SELECT id FROM monitor_incidents WHERE certificate_id=c.id AND closed_at IS NULL
    ORDER BY opened_at DESC LIMIT 1) i ON true
  WHERE $2='' OR strpos(lower(c.name),lower($2))>0 OR s.matched
    OR EXISTS(SELECT FROM unnest(c.domains) AS domain WHERE strpos(lower(domain),lower($2))>0)
), ranked AS (
  SELECT *, (row_number() OVER (ORDER BY attention DESC,created_at DESC,id)-1)/$6::int+1 AS page
  FROM matches WHERE CASE $3::text WHEN 'attention' THEN attention WHEN 'expiring' THEN expiring ELSE true END
), chosen AS (
  SELECT COALESCE(max(page) FILTER (WHERE id::text=$4),least($5::bigint,coalesce(max(page),1))) AS page FROM ranked
), items AS (
  SELECT c.id,c.name,c.domains,c.status,c.owner_user_id::text=$7 AS "canManage",c.key_algorithm AS "keyAlgorithm",c.validation_mode AS "validationMode",
         c.last_error_code AS "errorCode",c.last_error AS "lastError",c.not_before AS "notBefore",c.not_after AS "notAfter",
         c.renew_before_days AS "renewBeforeDays",p.next_check AS "nextCheck",p.advanced AS "advancedRenewal",
         r.incident AS "incidentId",c.waiting AS "waitingDNS",r.attention,r.expiring,c.created_at,
         COALESCE((SELECT jsonb_agg(to_jsonb(s)-'certificate_id' ORDER BY s.name,s.id)
                   FROM sites s WHERE s.certificate_id=c.id),'[]') AS sites
  FROM ranked r JOIN chosen USING(page) JOIN visible c USING(id)
  LEFT JOIN LATERAL (
    SELECT min(a.next_run_at) AS next_check,bool_or(NOT a.lifecycle_managed) AS advanced
    FROM automation_tasks a WHERE a.certificate_id=c.id AND a.owner_user_id=c.owner_user_id
    AND a.enabled AND a.deleted_at IS NULL AND a.action_type='renew_certificate'
  ) p ON true
)
SELECT now(),count(*),count(*) FILTER(WHERE attention),count(*) FILTER(WHERE expiring),
       (SELECT page FROM chosen),
       COALESCE((SELECT jsonb_agg(to_jsonb(i)-'created_at' ORDER BY attention DESC,created_at DESC,id) FROM items i),'[]')
FROM matches

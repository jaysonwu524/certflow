-- The caller serializes evaluations across replicas. Emit only transitions,
-- in the same transaction as the matching incident.
WITH active AS MATERIALIZED (
 SELECT * FROM monitor_incidents WHERE closed_at IS NULL
), eligible AS (
 SELECT a.id,a.action_type,a.next_run_at,c.id AS cert,c.owner_user_id,c.name,v.not_after,
        c.renew_before_days,v.created_at
 FROM automation_tasks a
 JOIN certificates c ON c.id=a.certificate_id AND c.deleted_at IS NULL
 JOIN certificate_versions v ON v.id=c.current_certificate_version_id
 WHERE a.enabled AND a.deleted_at IS NULL AND c.owner_user_id IS NOT NULL
   AND c.status NOT IN ('disabled','revoked') AND v.revoked_at IS NULL
   AND (a.action_type<>'deploy_alb' OR EXISTS(
     SELECT FROM certificate_site_links l WHERE l.task_id=a.id AND l.auto_deploy))
   AND NOT EXISTS(SELECT FROM automation_runs r WHERE r.automation_task_id=a.id
                  AND r.status IN ('queued','running','waiting_user'))
   AND NOT EXISTS(SELECT FROM jobs j WHERE j.status IN ('queued','running','waiting_user')
     AND (j.automation_task_id=a.id OR (a.action_type='renew_certificate' AND j.kind IN ('renew','issue')
                                      AND j.payload->>'certificate_id'=c.id::text)))
), problems(kind,component,owner_id,certificate_id,name,severity) AS (
 SELECT 'scan',stage,NULL::uuid,NULL::uuid,stage,'critical'
 FROM scheduler_stages WHERE failures>=2 OR COALESCE(succeeded_at,initialized_at)<=now()-interval '90 minutes'
 UNION ALL
 SELECT 'worker','queue',NULL,NULL,'worker','critical'
 WHERE EXISTS(SELECT FROM jobs WHERE (status='queued' AND next_run_at<=now()-interval '10 minutes')
              OR (status='running' AND lease_expires_at<=now()-interval '2 minutes'))
 OR (EXISTS(SELECT FROM active WHERE kind='worker')
     AND NOT EXISTS(SELECT FROM service_progress WHERE worker_poll>now()-interval '2 minutes'))
 UNION ALL
 SELECT 'overdue',id::text,owner_user_id,cert,name,
        CASE WHEN not_after<=now()+interval '7 days' THEN 'critical' ELSE 'warning' END
 FROM eligible WHERE next_run_at<=now()-interval '75 minutes'
 UNION ALL
 SELECT DISTINCT 'renewal_risk',cert::text,owner_user_id,cert,name,'critical'
 FROM eligible a WHERE action_type='renew_certificate'
 AND NOT EXISTS(SELECT FROM eligible b WHERE b.cert=a.cert AND b.action_type='renew_certificate'
                AND b.next_run_at<=now()-interval '75 minutes')
 AND greatest(a.created_at,not_after-renew_before_days*interval '1 day')<=now()-interval '26 hours'
 AND NOT EXISTS(SELECT FROM jobs j WHERE j.payload->>'certificate_id'=a.cert::text AND j.kind IN ('issue','renew')
                AND j.updated_at>now()-interval '26 hours')
 UNION ALL
 SELECT DISTINCT 'channel',d.channel,NULL::uuid,NULL::uuid,d.channel,'warning'
 FROM notification_deliveries d JOIN realtime_events e ON e.id=d.realtime_event_id
 WHERE d.status='failed' AND e.topic<>'monitor.incident'
 AND NOT EXISTS(SELECT FROM notification_deliveries ok WHERE ok.owner_user_id=d.owner_user_id
  AND ok.channel=d.channel AND ok.endpoint_id IS NOT DISTINCT FROM d.endpoint_id
  AND ok.status='succeeded' AND ok.updated_at>d.updated_at)
 UNION ALL
 SELECT DISTINCT 'channel',provider,NULL::uuid,NULL::uuid,provider,'warning'
 FROM notification_bots WHERE enabled AND paused
), opened AS (
 INSERT INTO monitor_incidents(kind,component,owner_id,certificate_id,name,severity)
 SELECT * FROM problems
 ON CONFLICT(kind,component) WHERE closed_at IS NULL DO UPDATE SET severity=excluded.severity
 WHERE monitor_incidents.severity='warning' AND excluded.severity='critical'
 RETURNING *
), closed AS (
 UPDATE monitor_incidents i SET closed_at=now(),resolution=CASE
 WHEN i.kind='overdue' AND NOT EXISTS(SELECT FROM automation_tasks a WHERE a.id::text=i.component
 AND a.enabled AND a.deleted_at IS NULL) THEN 'disabled' ELSE 'recovered' END
 WHERE i.closed_at IS NULL AND i.kind IN ('overdue','worker','scan','renewal_risk','channel')
 AND NOT EXISTS(SELECT FROM problems p WHERE p.kind=i.kind AND p.component=i.component)
 RETURNING *
), changes AS (
 SELECT o.*,CASE WHEN EXISTS(SELECT FROM active a WHERE a.id=o.id) THEN 'escalated' ELSE 'failed' END outcome FROM opened o
 UNION ALL SELECT c.*,resolution FROM closed c
)
SELECT certflow_emit_realtime_event(u.id,'monitor.incident','incident',i.id,i.outcome,
 jsonb_build_object('kind',i.kind,'component',i.component,'severity',i.severity,
 'certificateId',i.certificate_id,'name',i.name,'status',i.outcome))
FROM changes i JOIN users u ON (u.id=i.owner_id OR (u.role='admin' AND i.kind<>'renewal_risk'))
AND u.deleted_at IS NULL AND u.status='active';

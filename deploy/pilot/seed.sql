-- No cloud material, scheduled work, external addresses or active issuers.
BEGIN;
INSERT INTO users (id,email,password_hash,role,email_verified_at)
SELECT gen_random_uuid(),'owner@example.test',password_hash,'user',now() FROM users WHERE role='admin';
SELECT id AS owner FROM users WHERE email='owner@example.test' \gset
INSERT INTO cloud_credentials(id,name,provider,credential_hint,status,owner_user_id)
VALUES(gen_random_uuid(),'test-only','aliyun','','disabled',:'owner') RETURNING id AS cloud \gset
INSERT INTO certificates(id,name,key_algorithm,challenge_type,status,owner_user_id)
VALUES(gen_random_uuid(),'rc.example.test','ecdsa_p256','dns_01','pending',:'owner') RETURNING id AS cert \gset
INSERT INTO certificate_domains(id,certificate_id,domain,position)
VALUES(gen_random_uuid(),:'cert','rc.example.test',0);
INSERT INTO deployment_targets(id,name,type,cloud_credential_id,config,status,owner_user_id)
SELECT gen_random_uuid(),label,'aliyun_alb',:'cloud',
       jsonb_build_object('listener_id',label,'hostname','rc.example.test','region_id','cn-hangzhou'),
       'active',:'owner'
FROM unnest(ARRAY['auto','manual','legacy','paused']) label;
INSERT INTO certificate_deployments(id,certificate_id,deployment_target_id,auto_deploy,owner_user_id)
SELECT gen_random_uuid(),:'cert',id,name='auto',:'owner'
FROM deployment_targets WHERE name IN ('auto','manual');
INSERT INTO automation_tasks(id,name,certificate_id,action_type,interval_minutes,owner_user_id,enabled,next_run_at)
SELECT gen_random_uuid(),name,:'cert','deploy_alb',360,:'owner',name='legacy',now()+interval '7 days'
FROM deployment_targets WHERE name IN ('legacy','paused');
INSERT INTO automation_task_targets(automation_task_id,deployment_target_id)
SELECT a.id,t.id FROM automation_tasks a JOIN deployment_targets t USING(name);
COMMIT;

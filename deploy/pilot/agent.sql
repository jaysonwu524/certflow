-- Candidate database only. Independent of the upgrade fixture and all deployment targets.
BEGIN;
INSERT INTO certificates(id,name,key_algorithm,challenge_type,status,owner_user_id)
SELECT gen_random_uuid(),'agent.example.test','ecdsa_p256','dns_01','issued',id
FROM users WHERE email='owner@example.test' RETURNING id AS cert \gset
INSERT INTO certificate_domains(id,certificate_id,domain,position)
VALUES(gen_random_uuid(),:'cert','agent.example.test',0);
INSERT INTO certificate_versions(id,certificate_id,serial_number,sha256_fingerprint,
    certificate_ciphertext,private_key_ciphertext,chain_ciphertext,not_before,not_after)
VALUES(gen_random_uuid(),:'cert','1',:'fingerprint','unused','unused','unused',
    now()-interval '1 minute',now()+interval '60 days') RETURNING id AS version_id \gset
UPDATE certificates SET current_certificate_version_id=:'version_id' WHERE id=:'cert';
COMMIT;

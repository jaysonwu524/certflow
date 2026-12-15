-- Explicit opt-in. Existing targets keep their legacy inspection policy.
CREATE TABLE site_check_plans (
 certificate_id uuid REFERENCES certificates(id),
 target_id uuid REFERENCES deployment_targets(id),
 mode text NOT NULL CHECK(mode IN ('direct','independent','unknown')),
 revision uuid NOT NULL DEFAULT gen_random_uuid(),
 next_check timestamptz NOT NULL DEFAULT now(),
 since timestamptz,
 misses int NOT NULL DEFAULT 0,
 PRIMARY KEY(certificate_id,target_id)
);
CREATE TABLE site_checks (
 id bigserial PRIMARY KEY,
 certificate_id uuid NOT NULL REFERENCES certificates(id),
 target_id uuid NOT NULL REFERENCES deployment_targets(id),
 owner_id uuid NOT NULL REFERENCES users(id),
 version_id uuid NOT NULL REFERENCES certificate_versions(id),
 config_version int NOT NULL,
 revision uuid NOT NULL,
 hostname text NOT NULL,
 mode text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 token uuid,
 lease_until timestamptz,
 completed_at timestamptz,
 superseded boolean NOT NULL DEFAULT false,
 report jsonb
);
CREATE UNIQUE INDEX site_checks_active ON site_checks(certificate_id,target_id) WHERE completed_at IS NULL;
CREATE INDEX site_checks_history ON site_checks(certificate_id,target_id,id DESC);
CREATE INDEX site_checks_queue ON site_checks(created_at) WHERE completed_at IS NULL;

CREATE VIEW check_sources AS
 SELECT p.certificate_id,p.target_id,p.mode,p.revision,p.next_check,c.owner_user_id AS owner_id,
 v.id AS version_id,t.config_version,t.config->>'hostname' AS hostname
 FROM site_check_plans p JOIN certificates c ON c.id=p.certificate_id
 JOIN certificate_versions v ON v.id=c.current_certificate_version_id AND v.revoked_at IS NULL
 JOIN deployment_targets t ON t.id=p.target_id AND t.owner_user_id=c.owner_user_id
 WHERE c.deleted_at IS NULL AND c.status NOT IN ('disabled','revoked')
 AND t.deleted_at IS NULL AND t.status='active' AND coalesce(t.config->>'hostname','')<>''
 AND EXISTS(SELECT FROM certificate_site_links l WHERE l.certificate_id=c.id
 AND l.deployment_target_id=t.id AND l.owner_user_id=c.owner_user_id);

CREATE FUNCTION enqueue_site_checks(cert uuid DEFAULT NULL, target uuid DEFAULT NULL) RETURNS void LANGUAGE sql AS $$
 INSERT INTO site_checks(certificate_id,target_id,mode,revision,owner_id,version_id,config_version,hostname)
 SELECT certificate_id,target_id,mode,revision,owner_id,version_id,config_version,hostname
 FROM check_sources s WHERE (cert IS NULL AND next_check<=now() OR certificate_id=cert AND target_id=target)
 AND NOT EXISTS(SELECT FROM site_sync_pauses WHERE certificate_id=s.certificate_id AND deployment_target_id=s.target_id)
 ON CONFLICT DO NOTHING;
$$;

CREATE FUNCTION check_deployed_site() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE cert uuid;
BEGIN
 SELECT certificate_id INTO cert FROM certificate_versions WHERE id=NEW.certificate_version_id;
 UPDATE site_check_plans SET next_check=now() WHERE certificate_id=cert AND target_id=NEW.target_id;
 PERFORM enqueue_site_checks(cert,NEW.target_id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER check_deployed_site AFTER INSERT OR UPDATE OF deployed_at ON site_deployment_results
FOR EACH ROW EXECUTE FUNCTION check_deployed_site();

-- Editing a target invalidates even a still-running check. Re-evaluate only
-- after the current configuration has been read again.
CREATE FUNCTION check_edited_site() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE site_check_plans SET next_check=now(),since=NULL,misses=0 WHERE target_id=NEW.id;
 RETURN NEW;
END;
$$;
CREATE TRIGGER check_edited_site AFTER UPDATE OF config_version ON deployment_targets
FOR EACH ROW EXECUTE FUNCTION check_edited_site();

CREATE FUNCTION check_changed_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE site_check_plans SET next_check=now(),since=NULL,misses=0,revision=gen_random_uuid()
 WHERE certificate_id=NEW.id;
 RETURN NEW;
END;
$$;
CREATE TRIGGER check_changed_version AFTER UPDATE OF current_certificate_version_id ON certificates
FOR EACH ROW WHEN (OLD.current_certificate_version_id IS DISTINCT FROM NEW.current_certificate_version_id)
EXECUTE FUNCTION check_changed_version();

CREATE FUNCTION close_disabled_check() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM certificate_incidents WHERE operation='verification' AND certificate_id=OLD.certificate_id
 AND target_key=OLD.target_id::text;
 RETURN OLD;
END;
$$;
CREATE TRIGGER close_disabled_check AFTER DELETE ON site_check_plans
FOR EACH ROW EXECUTE FUNCTION close_disabled_check();

-- No backfill. Existing bindings retain their original delivery policy.
CREATE TABLE alb_inventory (
 owner_id uuid NOT NULL REFERENCES users(id),
 credential_id uuid NOT NULL REFERENCES cloud_credentials(id),
 region text NOT NULL,
 version_id uuid NOT NULL REFERENCES cloud_credential_versions(id),
 account text NOT NULL,
 scanned_at timestamptz NOT NULL DEFAULT now(),
 complete boolean NOT NULL,
 entries jsonb NOT NULL,
 PRIMARY KEY(owner_id,credential_id,region)
);
CREATE TABLE takeover_plans (
 id uuid PRIMARY KEY,
 owner_id uuid NOT NULL REFERENCES users(id),
 credential_id uuid NOT NULL REFERENCES cloud_credentials(id),
 region text NOT NULL,
 spec jsonb NOT NULL,
 digest text NOT NULL,
 state text NOT NULL CHECK(state IN ('preview','observing','waiting','review','accepted','cancelled')),
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL DEFAULT now()+interval '10 minutes',
 next_check timestamptz,
 certificate_id uuid REFERENCES certificates(id),
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX takeover_expiry ON takeover_plans(created_at) WHERE state='preview';
CREATE INDEX takeover_owner ON takeover_plans(owner_id,created_at DESC);
CREATE INDEX takeover_due ON takeover_plans(next_check) WHERE state IN ('waiting','observing');

-- Use the same conservative listener identity as legacy policy checks. Claims
-- survive a pause or a failed initial issuance, but not an explicit detach.
CREATE TABLE takeover_claims (
 listener text PRIMARY KEY,
 plan_id uuid NOT NULL REFERENCES takeover_plans(id),
 baseline text NOT NULL,
 target_id uuid UNIQUE REFERENCES deployment_targets(id),
 repair boolean NOT NULL DEFAULT false,
 observed text,
 switched_at timestamptz
);
CREATE TABLE takeover_changes (
 plan_id uuid NOT NULL REFERENCES takeover_plans(id),
 listener text NOT NULL,
 expected text NOT NULL,
 observed text NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT now()
);
CREATE FUNCTION forget_takeover_claim() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM takeover_claims WHERE target_id=OLD.deployment_target_id;
 RETURN OLD;
END;
$$;
CREATE TRIGGER forget_takeover_claim AFTER UPDATE OF enabled ON certificate_deployments
FOR EACH ROW WHEN (OLD.enabled AND NOT NEW.enabled) EXECUTE FUNCTION forget_takeover_claim();

CREATE TRIGGER remove_takeover_claim AFTER DELETE ON certificate_deployments
FOR EACH ROW WHEN (OLD.enabled) EXECUTE FUNCTION forget_takeover_claim();

-- Routine verification and account URL refreshes do not change issuance
-- settings. Only a configuration edit invalidates a previously reviewed plan.
ALTER TABLE acme_accounts ADD COLUMN config_version int NOT NULL DEFAULT 1;

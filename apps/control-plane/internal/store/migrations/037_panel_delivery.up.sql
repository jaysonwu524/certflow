ALTER TABLE panel_plans
 ADD COLUMN following boolean NOT NULL DEFAULT false,
 ADD COLUMN delivery jsonb,
 ADD CONSTRAINT panel_follow_authority CHECK(NOT following OR (mode='follow' AND state='acknowledged'));
CREATE INDEX panel_follow_version ON panel_plans(certificate_id) WHERE following;

-- A committed intent precedes each site mutation. Retain prior attempts
-- even when the plan moves to a later certificate version.
CREATE TABLE panel_attempts (
 plan_id uuid NOT NULL REFERENCES panel_plans(id) ON DELETE CASCADE,
 revision bigint NOT NULL,
 version_id uuid NOT NULL REFERENCES certificate_versions(id),
 receipt jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(plan_id,revision)
);

CREATE FUNCTION panel_delivery_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 outcome text;
BEGIN
 IF NEW.reason='sending' OR (NEW.delivery IS NULL AND NOT OLD.following) THEN RETURN NEW; END IF;
 IF NEW.state='review' OR NEW.reason='origin' THEN
   IF OLD.reason IN ('origin','unconfirmed','restore_failed','changed','read') THEN RETURN NEW; END IF;
   outcome:='failed';
 ELSIF (NEW.state IN ('verified','acknowledged') OR NEW.reason='restored')
       AND OLD.reason IN ('origin','unconfirmed','restore_failed') THEN
   outcome:='recovered';
 ELSE RETURN NEW;
 END IF;
 PERFORM certflow_emit_realtime_event(c.owner_user_id,'certificate.incident','certificate',c.id,outcome,
   jsonb_build_object('kind','deploy','certificateId',c.id,'name',c.name,'site',NEW.scope->'site'->>'primaryDomain',
     'panelPlanId',NEW.id,'status',outcome,'reason',NEW.reason))
 FROM certificates c WHERE c.id=NEW.certificate_id;
 RETURN NEW;
END;
$$;
CREATE TRIGGER panel_delivery_event AFTER UPDATE ON panel_plans FOR EACH ROW EXECUTE FUNCTION panel_delivery_event();

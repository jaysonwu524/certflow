-- The first confirmed action survives later changes to plans and bindings.
-- Do not reconstruct it from current state for existing accounts.
ALTER TABLE operations_activation_start ADD COLUMN entry_started_at timestamptz NOT NULL DEFAULT now();
CREATE TABLE operations_first_entry (
    owner_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    entered_at timestamptz NOT NULL,
    entry text NOT NULL CHECK (entry IN ('application','takeover','observe'))
);

CREATE FUNCTION operations_capture_entry() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    account uuid;
    route text;
BEGIN
    IF TG_TABLE_NAME='certificates' THEN
        account := NEW.owner_user_id;
        route := 'application';
    ELSIF TG_TABLE_NAME='takeover_plans' THEN
        account := NEW.owner_id;
        route := CASE WHEN NEW.state='observing' THEN 'observe' ELSE 'takeover' END;
    ELSE
        SELECT owner_id INTO account FROM panel_connections WHERE id=NEW.panel_id;
        route := CASE WHEN NEW.mode='observe' THEN 'observe' ELSE 'takeover' END;
    END IF;
    INSERT INTO operations_first_entry(owner_id,entered_at,entry)
    SELECT id,now(),route FROM users WHERE id=account
      AND now() BETWEEN created_at AND created_at+interval '168 hours'
    ON CONFLICT(owner_id) DO UPDATE SET entered_at=excluded.entered_at,entry=excluded.entry
      WHERE excluded.entered_at<operations_first_entry.entered_at;
    RETURN NEW;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'Operations entry unavailable (%)', SQLSTATE;
    RETURN NEW;
END;
$$;

-- Immediate ALB takeover creates a certificate in the same transaction.
-- Record confirmation first. Equal transaction timestamps preserve that route.
CREATE CONSTRAINT TRIGGER operations_application AFTER INSERT ON certificates
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION operations_capture_entry();
CREATE TRIGGER operations_takeover_entry AFTER UPDATE OF state ON takeover_plans
 FOR EACH ROW WHEN (OLD.state='preview' AND NEW.state IN ('observing','waiting','accepted'))
 EXECUTE FUNCTION operations_capture_entry();
CREATE TRIGGER operations_panel_entry AFTER UPDATE OF state ON panel_plans
 FOR EACH ROW WHEN (OLD.state='preview' AND NEW.state IN ('observing','pending'))
 EXECUTE FUNCTION operations_capture_entry();

ALTER TABLE operations_costs ADD COLUMN sources jsonb NOT NULL DEFAULT '{}';

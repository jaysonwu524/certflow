CREATE TABLE scheduler_stages (
    stage text PRIMARY KEY,
    initialized_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    finished_at timestamptz,
    succeeded_at timestamptz,
    failures int NOT NULL DEFAULT 0,
    error_code text NOT NULL DEFAULT '',
    affected int NOT NULL DEFAULT 0
);
INSERT INTO scheduler_stages(stage) VALUES ('renewal'),('delivery'),('inspection'),('expiry');

CREATE TABLE service_progress (
    instance_id text PRIMARY KEY,
    heartbeat timestamptz,
    worker_poll timestamptz
);

CREATE TABLE monitor_incidents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind text NOT NULL,
    component text NOT NULL,
    owner_id uuid REFERENCES users(id),
    certificate_id uuid REFERENCES certificates(id),
    name text NOT NULL,
    severity text NOT NULL,
    opened_at timestamptz NOT NULL DEFAULT now(),
    closed_at timestamptz,
    resolution text
);
CREATE UNIQUE INDEX monitor_open_idx ON monitor_incidents(kind,component) WHERE closed_at IS NULL;
CREATE INDEX monitor_owner_idx ON monitor_incidents(owner_id,opened_at DESC);

-- A failed notification channel must not receive its own failure report.
CREATE FUNCTION skip_broken_channel() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT FROM realtime_events WHERE id=NEW.realtime_event_id AND topic='monitor.incident'
           AND payload->>'kind'='channel' AND payload->>'component'=NEW.channel AND status='failed')
 THEN RETURN NULL; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER skip_broken_channel BEFORE INSERT ON notification_deliveries
FOR EACH ROW EXECUTE FUNCTION skip_broken_channel();

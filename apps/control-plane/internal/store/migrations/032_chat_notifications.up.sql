-- Keep chat work separate from email and generic webhook workers, including
-- during upgrades. Existing endpoints are never copied or automatically enabled.
CREATE TABLE notification_bots (
    owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider text NOT NULL CHECK (provider IN ('feishu','dingtalk','wecom')),
    destination bytea NOT NULL,
    signed boolean NOT NULL,
    enabled boolean NOT NULL DEFAULT false,
    renewals boolean NOT NULL DEFAULT false,
    paused boolean NOT NULL DEFAULT false,
    revision bigint NOT NULL DEFAULT 1,
    PRIMARY KEY (owner_id,provider)
);

CREATE TABLE bot_deliveries (
    id bigserial PRIMARY KEY,
    owner_id uuid NOT NULL,
    provider text NOT NULL,
    revision bigint NOT NULL,
    event_id bigint REFERENCES realtime_events(id) ON DELETE CASCADE,
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','succeeded','failed','cancelled')),
    attempts integer NOT NULL DEFAULT 0,
    error_code text NOT NULL DEFAULT '',
    available_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (owner_id,provider) REFERENCES notification_bots(owner_id,provider) ON DELETE CASCADE,
    UNIQUE (owner_id,provider,event_id)
);
CREATE INDEX bot_history ON bot_deliveries(owner_id,provider,id DESC);
CREATE INDEX bot_queue ON bot_deliveries(available_at,id) WHERE status IN ('queued','running');
CREATE UNIQUE INDEX bot_pending_test ON bot_deliveries(owner_id,provider)
    WHERE event_id IS NULL AND status IN ('queued','running');

CREATE FUNCTION queue_bot_deliveries() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO bot_deliveries(owner_id,provider,revision,event_id)
    SELECT b.owner_id,b.provider,b.revision,NEW.id
    FROM notification_bots b
    WHERE b.owner_id=NEW.owner_user_id AND b.enabled AND NOT b.paused
      AND (NEW.topic IN ('certificate.expiry','certificate.incident','takeover.review','monitor.incident')
        OR (b.renewals AND NEW.topic='certificate.status' AND NEW.status='issued' AND NEW.payload->>'kind'='renew'))
      AND NOT (NEW.topic='monitor.incident' AND COALESCE(NEW.payload->>'kind','')='channel'
               AND COALESCE(NEW.payload->>'component','')=b.provider)
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END;
$$;
CREATE TRIGGER bot_event AFTER INSERT ON realtime_events
FOR EACH ROW EXECUTE FUNCTION queue_bot_deliveries();

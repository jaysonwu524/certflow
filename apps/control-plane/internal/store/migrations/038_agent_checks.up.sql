-- Read-only, outbound TLS verification. Targets are immutable per identity.
CREATE TABLE site_agents (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 name text NOT NULL,
 host text NOT NULL,
 port integer NOT NULL CHECK (port BETWEEN 1 AND 65535),
 grant_hash bytea,
 expires_at timestamptz NOT NULL DEFAULT now()+interval '10 minutes',
 public_key bytea,
 generation bigint NOT NULL DEFAULT 0,
 last_stamp bigint NOT NULL DEFAULT 0,
 seen_at timestamptz,
 observed text NOT NULL DEFAULT '',
 disabled boolean NOT NULL DEFAULT false,
 CHECK (disabled OR (grant_hash IS NULL) <> (public_key IS NULL))
);
CREATE INDEX site_agent_owner ON site_agents(owner_id);

CREATE TABLE agent_checks (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 agent_id uuid NOT NULL REFERENCES site_agents(id) ON DELETE CASCADE,
 request_id uuid NOT NULL,
 version_id uuid NOT NULL REFERENCES certificate_versions(id),
 expected text NOT NULL,
 observed text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'queued' CHECK (state IN
  ('queued','leased','cancelled','expired','verified','mismatch','unavailable')),
 lease_id uuid,
 lease_until timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),
 deadline timestamptz NOT NULL DEFAULT now()+interval '24 hours',
 finished_at timestamptz,
 UNIQUE(agent_id,request_id)
);
CREATE UNIQUE INDEX agent_one_check ON agent_checks(agent_id) WHERE state IN ('queued','leased');
CREATE INDEX agent_check_latest ON agent_checks(agent_id,created_at DESC);

-- No implicit migration of ALB targets. The row is both the reservation and
-- the durable work item. Only explicitly confirmed plans can reach the worker.
CREATE TABLE edge_plans (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 owner_id uuid NOT NULL REFERENCES users(id),
 certificate_id uuid NOT NULL REFERENCES certificates(id),
 version_id uuid NOT NULL REFERENCES certificate_versions(id),
 credential_id uuid NOT NULL REFERENCES cloud_credentials(id),
 credential_version uuid NOT NULL REFERENCES cloud_credential_versions(id),
 account text NOT NULL,
 product text NOT NULL CHECK(product IN ('cdn','dcdn')),
 hostname text NOT NULL,
 follow boolean NOT NULL,
 baseline jsonb NOT NULL,
 observed jsonb,
 desired text NOT NULL DEFAULT '',
 provider_request text NOT NULL DEFAULT '',
 sample jsonb,
 checked_at timestamptz,
 state text NOT NULL DEFAULT 'preview' CHECK(state IN ('preview','queued','checking','active','review','cancelled')),
 reason text NOT NULL DEFAULT '',
 expires_at timestamptz NOT NULL DEFAULT now()+interval '10 minutes',
 next_at timestamptz NOT NULL DEFAULT now(),
 deadline timestamptz,
 token uuid,
 lease_until timestamptz,
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX edge_reservation ON edge_plans(account,product,hostname)
 WHERE state NOT IN ('preview','cancelled');
CREATE INDEX edge_due ON edge_plans(next_at) WHERE state IN ('queued','checking');
CREATE INDEX edge_owner ON edge_plans(owner_id,updated_at DESC);
CREATE TABLE edge_versions (
 id bigserial PRIMARY KEY,
 plan_id uuid NOT NULL REFERENCES edge_plans(id),
 version_id uuid NOT NULL REFERENCES certificate_versions(id),
 baseline jsonb NOT NULL,
 desired text NOT NULL,
 provider_request text NOT NULL,
 observed jsonb,
 sample jsonb,
 updated_at timestamptz NOT NULL
);
CREATE INDEX edge_versions_plan ON edge_versions(plan_id,id DESC);

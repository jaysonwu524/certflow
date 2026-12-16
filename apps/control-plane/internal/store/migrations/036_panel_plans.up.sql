ALTER TABLE panel_connections ADD COLUMN key_version bigint NOT NULL DEFAULT 1;

-- Plans record authorization and verification only. No deployment job
-- consumes these rows. Pausing preserves the website reservation.
CREATE TABLE panel_plans (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 panel_id uuid NOT NULL REFERENCES panel_connections(id) ON DELETE CASCADE,
 origin text NOT NULL,
 key_version bigint NOT NULL,
 site_id bigint NOT NULL,
 mode text NOT NULL CHECK(mode IN ('observe','manual','follow')),
 certificate_id uuid REFERENCES certificates(id),
 version_id uuid REFERENCES certificate_versions(id),
 scope jsonb NOT NULL,
 state text NOT NULL DEFAULT 'preview' CHECK(state IN
  ('preview','observing','pending','verified','acknowledged','paused','review','stopped')),
 reason text NOT NULL DEFAULT '',
 revision bigint NOT NULL DEFAULT 1,
 expires_at timestamptz NOT NULL DEFAULT now()+interval '10 minutes',
 updated_at timestamptz NOT NULL DEFAULT now(),
 verified_at timestamptz,
 CHECK ((mode='observe' AND certificate_id IS NULL AND version_id IS NULL)
 OR (mode<>'observe' AND certificate_id IS NOT NULL AND version_id IS NOT NULL))
);
CREATE UNIQUE INDEX panel_site_claim ON panel_plans(origin,site_id)
 WHERE mode<>'observe' AND state NOT IN ('preview','stopped');
CREATE UNIQUE INDEX panel_plan_local ON panel_plans(panel_id,site_id)
 WHERE state NOT IN ('preview','stopped');
CREATE INDEX panel_preview_expiry ON panel_plans(expires_at) WHERE state='preview';

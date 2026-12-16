-- Read-only 1Panel connections, independent of certificate delivery.
CREATE TABLE panel_connections (
 id uuid PRIMARY KEY,
 owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 name text NOT NULL,
 origin text NOT NULL,
 key_ciphertext bytea NOT NULL,
 revision bigint NOT NULL DEFAULT 1,
 snapshot jsonb NOT NULL,
 checked_at timestamptz NOT NULL DEFAULT now(),
 attempted_at timestamptz NOT NULL DEFAULT now(),
 failed_step text NOT NULL DEFAULT '',
 UNIQUE(owner_id,origin)
);

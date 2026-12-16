-- Daily closing snapshots cannot establish when someone left or returned.
-- Record coverage independently, including samples with no managed accounts.
CREATE TABLE operations_sampling (
    day date PRIMARY KEY REFERENCES operations_days(day) ON DELETE CASCADE,
    last_sample timestamptz NOT NULL,
    continuous boolean NOT NULL
);
CREATE TABLE operations_membership (
    owner_id uuid NOT NULL,
    observed_at timestamptz NOT NULL,
    change text NOT NULL CHECK (change IN ('baseline','first','left','returned','excluded')),
    same_day boolean NOT NULL DEFAULT false,
    PRIMARY KEY (owner_id, observed_at)
);
CREATE INDEX operations_membership_period ON operations_membership(observed_at);

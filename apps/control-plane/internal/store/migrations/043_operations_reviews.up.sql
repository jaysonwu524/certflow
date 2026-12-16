-- Each revision freezes a monthly decision and the aggregates available at
-- the time. No participant identities, site names or payment details.
CREATE TABLE operations_reviews (
    month date NOT NULL,
    revision integer NOT NULL CHECK (revision > 0),
    recorded_at timestamptz NOT NULL DEFAULT now(),
    snapshot jsonb NOT NULL,
    PRIMARY KEY (month, revision)
);

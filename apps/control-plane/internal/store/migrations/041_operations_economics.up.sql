-- Use the same closing window for the trend, retention and attribution.
CREATE VIEW operations_closed_days AS
SELECT day FROM operations_days
WHERE definition=1 AND day<(now() AT TIME ZONE 'Asia/Shanghai')::date
 AND sampled_at>=(day+time '23:45') AT TIME ZONE 'Asia/Shanghai'
 AND sampled_at<(day+1)::timestamp AT TIME ZONE 'Asia/Shanghai';

-- Only operator-funded costs. Null means unreported, zero means confirmed free.
CREATE TABLE operations_costs (
 month date PRIMARY KEY CHECK (extract(day FROM month)=1),
 revision integer NOT NULL DEFAULT 1,
 fixed bigint CHECK(fixed>=0),
 variable bigint CHECK(variable>=0),
 minutes integer CHECK(minutes>=0),
 hourly bigint CHECK(hourly>=0),
 updated_at timestamptz NOT NULL DEFAULT now()
);

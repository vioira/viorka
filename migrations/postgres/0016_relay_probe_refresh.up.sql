ALTER TABLE relay_public_probes ADD COLUMN refresh_failures BIGINT NOT NULL DEFAULT 0 CHECK(refresh_failures BETWEEN 0 AND 3);
UPDATE relay_public_probes
SET due_at=to_char(checked_at::timestamptz AT TIME ZONE 'UTC' + interval '1 day','YYYY-MM-DD"T"HH24:MI:SS.US"000Z"')
WHERE state IN ('passed','failed','unavailable') AND checked_at!='';
DROP INDEX relay_public_probes_due;
CREATE INDEX relay_public_probes_due ON relay_public_probes(due_at,route_id);

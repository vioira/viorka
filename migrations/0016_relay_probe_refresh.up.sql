ALTER TABLE relay_public_probes ADD COLUMN refresh_failures INTEGER NOT NULL DEFAULT 0 CHECK(refresh_failures BETWEEN 0 AND 3);
UPDATE relay_public_probes
SET due_at=strftime('%Y-%m-%dT%H:%M:%f000000Z',checked_at,'+1 day')
WHERE state IN ('passed','failed','unavailable') AND checked_at!='' AND julianday(checked_at) IS NOT NULL;
DROP INDEX relay_public_probes_due;
CREATE INDEX relay_public_probes_due ON relay_public_probes(due_at,route_id);

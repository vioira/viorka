CREATE TABLE history_cleanup_policies (
  scope TEXT PRIMARY KEY NOT NULL CHECK(scope IN ('tasks','audit-logs')),
  revision BIGINT NOT NULL DEFAULT 1 CHECK(revision>=1),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
  retention_days INTEGER NOT NULL CHECK(retention_days BETWEEN 1 AND 36500),
  keep_count INTEGER NOT NULL DEFAULT 0 CHECK(keep_count BETWEEN 0 AND 2147483647),
  frequency TEXT NOT NULL CHECK(frequency IN ('hourly','daily')),
  hour_utc INTEGER NOT NULL CHECK(hour_utc BETWEEN 0 AND 23),
  kinds_json TEXT NOT NULL,
  states_json TEXT NOT NULL,
  next_run BIGINT NOT NULL CHECK((enabled=0 AND next_run=0) OR (enabled=1 AND next_run>0)),
  last_run BIGINT NOT NULL DEFAULT 0 CHECK(last_run>=0),
  last_result TEXT NOT NULL DEFAULT 'never' CHECK(last_result IN ('never','succeeded','failed')),
  last_deleted BIGINT NOT NULL DEFAULT 0 CHECK(last_deleted>=0)
);

INSERT INTO history_cleanup_policies(scope,retention_days,frequency,hour_utc,kinds_json,states_json,next_run)
VALUES ('tasks',90,'hourly',0,'["node.inspect","traffic.calibrate","agent.update"]','["succeeded","failed","cancelled","rolled_back"]',(CAST(FLOOR(EXTRACT(EPOCH FROM CURRENT_TIMESTAMP)) AS BIGINT)/3600+1)*3600),
       ('audit-logs',180,'daily',3,'["system"]','[]',((CAST(FLOOR(EXTRACT(EPOCH FROM CURRENT_TIMESTAMP)) AS BIGINT)-10800)/86400+1)*86400+10800);

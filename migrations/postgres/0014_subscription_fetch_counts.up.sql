CREATE TABLE subscription_fetch_counts (
  accessed_at BIGINT NOT NULL CHECK(accessed_at>0),
  format TEXT NOT NULL CHECK(format IN ('mihomo','sing-box','loon','shadowrocket','quantumult-x','surge','stash','generic')),
  successes BIGINT NOT NULL CHECK(successes>0),
  PRIMARY KEY(accessed_at,format)
);

CREATE TABLE subscription_fetch_coverage (
  id BIGINT PRIMARY KEY CHECK(id=1),
  complete_since BIGINT NOT NULL CHECK(complete_since>=0)
);

-- Exact history starts at migration. Recover whatever survived the old
-- per-subscription log limit and mark the preceding window incomplete.
INSERT INTO subscription_fetch_coverage VALUES
  (1,CASE WHEN EXISTS(SELECT 1 FROM users) THEN floor(extract(epoch FROM CURRENT_TIMESTAMP))::bigint ELSE 0 END);

WITH legacy AS (
  SELECT CASE WHEN pg_input_is_valid(left(at,19),'timestamp without time zone')
              THEN extract(epoch FROM left(at,19)::timestamp)::bigint END AS accessed_at,format
  FROM subscription_accesses
  WHERE result='ok' AND length(at)>=20 AND substr(at,11,1)='T'
    AND format IN ('mihomo','sing-box','loon','shadowrocket','quantumult-x','surge','stash','generic')
)
INSERT INTO subscription_fetch_counts(accessed_at,format,successes)
SELECT accessed_at,format,count(*) FROM legacy
WHERE accessed_at>floor(extract(epoch FROM CURRENT_TIMESTAMP))-86400
  AND accessed_at<=floor(extract(epoch FROM CURRENT_TIMESTAMP))
GROUP BY accessed_at,format;

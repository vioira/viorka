CREATE TABLE subscription_fetch_counts (
  accessed_at INTEGER NOT NULL CHECK(accessed_at>0),
  format TEXT NOT NULL CHECK(format IN ('mihomo','sing-box','loon','shadowrocket','quantumult-x','surge','stash','generic')),
  successes INTEGER NOT NULL CHECK(successes>0),
  PRIMARY KEY(accessed_at,format)
) STRICT;

CREATE TABLE subscription_fetch_coverage (
  id INTEGER PRIMARY KEY CHECK(id=1),
  complete_since INTEGER NOT NULL CHECK(complete_since>=0)
) STRICT;

-- Exact history starts at migration. Recover whatever survived the old
-- per-subscription log limit and mark the preceding window incomplete.
INSERT INTO subscription_fetch_coverage VALUES
  (1,CASE WHEN EXISTS(SELECT 1 FROM users) THEN unixepoch() ELSE 0 END);

WITH legacy AS (
  SELECT unixepoch(substr(at,1,19)) AS accessed_at,format
  FROM subscription_accesses
  WHERE result='ok' AND length(at)>=20 AND substr(at,11,1)='T'
    AND format IN ('mihomo','sing-box','loon','shadowrocket','quantumult-x','surge','stash','generic')
)
INSERT INTO subscription_fetch_counts(accessed_at,format,successes)
SELECT accessed_at,format,count(*) FROM legacy
WHERE accessed_at>unixepoch()-86400 AND accessed_at<=unixepoch()
GROUP BY accessed_at,format;

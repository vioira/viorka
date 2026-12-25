-- Keep the first covered instant with the business data, including on restore.
CREATE TABLE member_traffic_coverage (
    id INTEGER PRIMARY KEY CHECK(id=1),
    enabled_at_ms INTEGER NOT NULL CHECK(enabled_at_ms>0)
) STRICT;
INSERT INTO member_traffic_coverage VALUES (1,CAST(unixepoch('subsec')*1000 AS INTEGER));

CREATE TABLE member_traffic_hourly (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK(kind IN ('subscription','relay')),
    hour_start INTEGER NOT NULL CHECK(hour_start>=0 AND hour_start%3600=0),
    upload_bytes INTEGER NOT NULL CHECK(upload_bytes>=0),
    download_bytes INTEGER NOT NULL CHECK(download_bytes>=0),
    undirected_bytes INTEGER NOT NULL CHECK(undirected_bytes>=0),
    estimated_bytes INTEGER NOT NULL CHECK(estimated_bytes>=0),
    delayed_bytes INTEGER NOT NULL CHECK(delayed_bytes>=0),
    has_observation INTEGER NOT NULL CHECK(has_observation IN (0,1)),
    has_estimate INTEGER NOT NULL CHECK(has_estimate IN (0,1)),
    has_gap INTEGER NOT NULL CHECK(has_gap IN (0,1)),
    last_recorded_at INTEGER NOT NULL CHECK(last_recorded_at>=hour_start),
    -- Remember sparse gaps even when another meter reports an earlier hour later.
    preceding_gap_hours INTEGER NOT NULL DEFAULT 0 CHECK(preceding_gap_hours BETWEEN 0 AND hour_start/3600),
    PRIMARY KEY(user_id,kind,hour_start),
    CHECK(preceding_gap_hours=0 OR has_gap=1),
    CHECK(upload_bytes<=9223372036854775807-download_bytes-undirected_bytes),
    CHECK(estimated_bytes<=upload_bytes+download_bytes+undirected_bytes-delayed_bytes),
    CHECK(has_observation=1 OR (has_gap=1 AND has_estimate=0 AND upload_bytes+download_bytes+undirected_bytes=0)),
    CHECK(estimated_bytes=0 OR has_estimate=1),
    CHECK(delayed_bytes=0 OR has_gap=1)
) STRICT;

CREATE INDEX member_traffic_expiry ON member_traffic_hourly(hour_start);

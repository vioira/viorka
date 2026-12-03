CREATE TABLE metrics_history_replay (
  node_id TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
  bucket_start INTEGER NOT NULL CHECK(bucket_start>0 AND bucket_start%300=0),
  chart_start INTEGER NOT NULL CHECK(chart_start>=bucket_start AND chart_start<bucket_start+300 AND chart_start%30=0),
  run_id TEXT NOT NULL CHECK(length(run_id)=36),
  payload TEXT NOT NULL CHECK(length(payload)>0 AND length(payload)<=8192),
  PRIMARY KEY(node_id,bucket_start)
) STRICT;
CREATE INDEX idx_metrics_history_replay_time ON metrics_history_replay(bucket_start);
CREATE INDEX idx_metrics_history_replay_chart ON metrics_history_replay(node_id,chart_start);

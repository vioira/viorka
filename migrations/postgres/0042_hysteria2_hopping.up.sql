ALTER TABLE nodes ADD COLUMN hopping_capable INTEGER NOT NULL DEFAULT 0 CHECK (hopping_capable IN (0,1));
ALTER TABLE engine_targets ADD COLUMN requires_hopping INTEGER NOT NULL DEFAULT 0 CHECK (requires_hopping IN (0,1));
ALTER TABLE engine_operations ADD COLUMN requires_hopping INTEGER NOT NULL DEFAULT 0 CHECK (requires_hopping IN (0,1));

-- A reservation follows the lifetime of its parent listener, including
-- overlapping draft, in-flight and previously confirmed versions.
CREATE TABLE engine_hopping_reservations (
  engine_id TEXT NOT NULL,
  service_id TEXT NOT NULL,
  listen_host TEXT NOT NULL,
  listen_port BIGINT NOT NULL,
  network TEXT NOT NULL DEFAULT 'udp' CHECK (network='udp'),
  public_host TEXT NOT NULL,
  public_port BIGINT NOT NULL CHECK (public_port BETWEEN 1 AND 65535),
  public_start BIGINT NOT NULL CHECK (public_start BETWEEN 1 AND 65535),
  public_end BIGINT NOT NULL CHECK (public_end BETWEEN public_start AND 65535),
  local_start BIGINT NOT NULL CHECK (local_start BETWEEN 1 AND 65535),
  local_end BIGINT NOT NULL CHECK (local_end BETWEEN local_start AND 65535),
  CHECK (local_end-local_start=public_end-public_start),
  PRIMARY KEY(engine_id,service_id,listen_host,listen_port,public_host,public_port,public_start,public_end,local_start),
  FOREIGN KEY(engine_id,service_id,listen_host,listen_port,network)
    REFERENCES engine_port_reservations(engine_id,service_id,listen_host,listen_port,network) ON DELETE CASCADE
);
CREATE INDEX engine_hopping_public ON engine_hopping_reservations(public_host,public_start,public_end);

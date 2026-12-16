-- Replaced on every authenticated hello. An empty profile adds no restriction.
ALTER TABLE nodes ADD COLUMN engine_profile TEXT NOT NULL DEFAULT ''
  CHECK (engine_profile IN ('','sing-box','xray','realm'));

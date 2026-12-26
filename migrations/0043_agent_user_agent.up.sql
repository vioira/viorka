CREATE TABLE agent_user_agent_settings (
    id INTEGER PRIMARY KEY CHECK(id=1),
    revision INTEGER NOT NULL CHECK(revision>=1),
    mode TEXT NOT NULL CHECK(mode IN ('off','observe','enforce')),
    phase TEXT NOT NULL CHECK(phase IN ('stable','prepared','rotating')),
    values_encrypted TEXT NOT NULL,
    CHECK((revision=1 AND mode='off' AND phase='stable' AND values_encrypted='') OR (revision>1 AND values_encrypted!=''))
) STRICT;
INSERT INTO agent_user_agent_settings(id,revision,mode,phase,values_encrypted) VALUES(1,1,'off','stable','');

CREATE TABLE agent_user_agent_nodes (
    credential_id TEXT NOT NULL PRIMARY KEY REFERENCES agent_credentials(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL CHECK(revision>1),
    matched TEXT NOT NULL CHECK(length(matched) IN (0,64)),
    delivery TEXT NOT NULL CHECK(delivery IN ('pending','applied','failed','stale','unsupported')),
    checked_at TEXT NOT NULL
) STRICT;

CREATE TABLE node_registration_categories (
    token_id TEXT NOT NULL REFERENCES node_registration_tokens(id) ON DELETE CASCADE,
    category_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('group','tag')),
    PRIMARY KEY(token_id,category_id),
    FOREIGN KEY(category_id,kind) REFERENCES node_categories(id,kind) ON DELETE CASCADE
) STRICT;

CREATE UNIQUE INDEX registration_token_single_group ON node_registration_categories(token_id) WHERE kind='group';
CREATE INDEX registration_category_tokens ON node_registration_categories(category_id,kind);

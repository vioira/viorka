CREATE TABLE status_publication (
  id BIGINT NOT NULL,
  revision BIGINT NOT NULL,
  enabled BIGINT NOT NULL,
  category_revision BIGINT NOT NULL,
  CONSTRAINT status_publication_category_revision_check CHECK ((category_revision >= 1)),
  CONSTRAINT status_publication_enabled_check CHECK ((enabled IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT status_publication_id_check CHECK ((id = 1)),
  CONSTRAINT status_publication_revision_check CHECK ((revision >= 1)),
  CONSTRAINT status_publication_pkey PRIMARY KEY (id)
);

INSERT INTO status_publication (id, revision, enabled, category_revision) VALUES
  (1, 1, 0, 1);

CREATE TABLE status_nodes (
  node_id TEXT NOT NULL,
  alias TEXT NOT NULL,
  "position" BIGINT NOT NULL,
  cpu_cores BIGINT,
  CONSTRAINT status_nodes_alias_check CHECK (((length(alias) >= 1) AND (length(alias) <= 96))),
  CONSTRAINT status_nodes_cpu_cores_check CHECK (((cpu_cores >= 1) AND (cpu_cores <= 65536))),
  CONSTRAINT status_nodes_position_check CHECK (("position" >= 0)),
  CONSTRAINT status_nodes_pkey PRIMARY KEY (node_id),
  CONSTRAINT status_nodes_position_key UNIQUE ("position"),
  CONSTRAINT status_nodes_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE TABLE node_categories (
  id TEXT NOT NULL,
  kind TEXT NOT NULL,
  name TEXT NOT NULL,
  shared BIGINT NOT NULL,
  CONSTRAINT node_categories_kind_check CHECK ((kind IN ('group', 'tag'))),
  CONSTRAINT node_categories_name_check CHECK (((length(name) >= 1) AND (length(name) <= 64))),
  CONSTRAINT node_categories_shared_check CHECK ((shared IN ((0)::bigint, (1)::bigint))),
  CONSTRAINT node_categories_id_kind_key UNIQUE (id, kind),
  CONSTRAINT node_categories_kind_name_key UNIQUE (kind, name),
  CONSTRAINT node_categories_pkey PRIMARY KEY (id)
);

CREATE TABLE node_category_members (
  node_id TEXT NOT NULL,
  category_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  CONSTRAINT node_category_members_pkey PRIMARY KEY (node_id, category_id),
  CONSTRAINT node_category_members_category_id_kind_fkey FOREIGN KEY (category_id, kind) REFERENCES node_categories(id, kind) ON DELETE CASCADE,
  CONSTRAINT node_category_members_node_id_fkey FOREIGN KEY (node_id) REFERENCES nodes(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX node_single_group ON node_category_members (node_id) WHERE (kind = 'group');

CREATE TABLE status_exchange_rates (
  id BIGINT NOT NULL,
  fetched_day TEXT NOT NULL,
  quotes TEXT NOT NULL,
  CONSTRAINT status_exchange_rates_id_check CHECK ((id = 1)),
  CONSTRAINT status_exchange_rates_pkey PRIMARY KEY (id)
);

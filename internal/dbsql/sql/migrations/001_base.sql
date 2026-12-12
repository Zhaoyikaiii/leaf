CREATE TABLE vaults (
    id                 INTEGER PRIMARY KEY,
    root               TEXT NOT NULL,
    schema_hash        TEXT NOT NULL DEFAULT '',
    folder_hierarchies TEXT NOT NULL DEFAULT '[]',
    supersession_relation TEXT NOT NULL DEFAULT '',
    property_schema    TEXT NOT NULL DEFAULT '{}',
    graph_revision     INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE notes (
    path         TEXT PRIMARY KEY NOT NULL,
    title        TEXT NOT NULL,
    entity       TEXT NOT NULL DEFAULT 'note',
    aliases      TEXT NOT NULL DEFAULT '[]',
    tags         TEXT NOT NULL DEFAULT '[]',
    properties   TEXT NOT NULL DEFAULT '{}',
    content      TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    headings     TEXT NOT NULL
);

CREATE TABLE links (
    id              INTEGER PRIMARY KEY,
    origin          TEXT NOT NULL REFERENCES notes(path) ON DELETE CASCADE,
    source          TEXT NOT NULL DEFAULT '',
    ordinal         INTEGER NOT NULL,
    kind            TEXT NOT NULL, -- wikilink | markdown | embed | property | outline
    relation        TEXT NOT NULL, -- 经 schema.yaml 归一化后的标准关系名
    hierarchy       TEXT NOT NULL DEFAULT '', -- 声明该边的可选层级规则名
    tree_scope      TEXT NOT NULL DEFAULT '',
    is_hierarchy    INTEGER NOT NULL DEFAULT 0,
    label           TEXT NOT NULL,
    raw             TEXT NOT NULL, -- 目标原始引用
    raw_source      TEXT NOT NULL DEFAULT '', -- 仅 outline 边使用，存子节点原始引用
    fragment        TEXT NOT NULL,
    snippet         TEXT NOT NULL DEFAULT '',
    target          TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT '',
    fragment_status TEXT NOT NULL DEFAULT '',
    target_line     INTEGER NOT NULL DEFAULT 0
);

CREATE UNIQUE INDEX link_origin_ordinal ON links(origin, ordinal);
CREATE INDEX link_source_target ON links(source, target);
CREATE INDEX link_target_source ON links(target, source);
CREATE INDEX link_unresolved ON links(id) WHERE status = '';

CREATE TABLE chunks (
    id           INTEGER PRIMARY KEY,
    path         TEXT NOT NULL REFERENCES notes(path) ON DELETE CASCADE,
    ordinal      INTEGER NOT NULL,
    heading      TEXT NOT NULL,
    content      TEXT NOT NULL,
    content_hash TEXT NOT NULL
);

CREATE UNIQUE INDEX chunk_path_ordinal ON chunks(path, ordinal);
CREATE INDEX chunk_content_hash ON chunks(content_hash);

CREATE TABLE semantic_vectors (
    id           INTEGER PRIMARY KEY,
    model_key    TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    vector       BLOB NOT NULL
);

CREATE UNIQUE INDEX semanticvector_model_key_content_hash
    ON semantic_vectors(model_key, content_hash);

package migrations

import "embed"

// Files contains the SQLite baseline and subsequent ordered migrations.
//
//go:embed *.up.sql
var Files embed.FS

// PostgresFiles contains the corresponding PostgreSQL baseline and migrations.
//
//go:embed postgres/*.up.sql
var PostgresFiles embed.FS

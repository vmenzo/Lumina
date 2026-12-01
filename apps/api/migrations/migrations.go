// Package migrations embeds the versioned SQL schema migrations
// (NNNN_name.sql) that db.Migrate applies at API and worker startup.
// Applied files are immutable: their checksums are recorded in
// schema_migrations and verified on every start.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS

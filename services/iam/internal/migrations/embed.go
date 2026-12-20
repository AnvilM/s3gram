// Package migrations embeds the SQL migrations of the iam database.
package migrations

import "embed"

// FS contains the goose migrations.
//
//go:embed *.sql
var FS embed.FS

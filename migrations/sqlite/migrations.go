package sqlite

import "embed"

// FS contains the SQLite migrations embedded into the application binary.
//
//go:embed *.sql
var FS embed.FS

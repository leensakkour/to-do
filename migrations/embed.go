// Package migrations embeds the .sql migration files into the compiled binary.
//
// WHY embed?  //go:embed bakes files into the Go binary at build time.
// The container then needs ONLY the binary — no COPY of a migrations/
// folder, no risk of forgetting it. Fewer moving parts in the image.
package migrations

import "embed"

// FS holds every *.sql file in this directory.
//
//go:embed *.sql
var FS embed.FS

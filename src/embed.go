package main

import "embed"

// embeddedFS contains the web UI, the SQLite database and every monster icon,
// so a single binary is a complete deployment.
//
//go:embed web db
var embeddedFS embed.FS

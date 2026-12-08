// Package web embeds the frontend (HTML/CSS/JS) into the Go binary.
//
// WHY EMBED? One deployable artifact: `docker run todo` serves the API,
// the pages AND the assets. No nginx sidecar, no volume to mount, and
// impossible to forget the static files in a release.
package web

import "embed"

// FS holds index.html, login.html, register.html and the static/ tree.
//
//go:embed index.html login.html register.html static
var FS embed.FS

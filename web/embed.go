// Package web embeds the built frontend assets served by excaly.
package web

import "embed"

// FS holds the built frontend assets from web/dist. The all: prefix includes
// dot files such as .gitkeep, so the embed works on a fresh checkout.
//
//go:embed all:dist
var FS embed.FS

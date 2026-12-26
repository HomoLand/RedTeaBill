package webembed

import "embed"

// DistFS embeds the compiled React frontend assets from web/dist.
//
//go:embed all:dist
var DistFS embed.FS

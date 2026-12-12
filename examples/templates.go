// Package examples embeds a pristine copy for each desktop sample vault.
package examples

import "embed"

//go:embed Atlas
var Atlas embed.FS

//go:embed Workspace
var Workspace embed.FS

//go:embed research
var Research embed.FS

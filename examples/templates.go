// Package examples embeds a pristine copy for each desktop sample vault.
package examples

import "embed"

//go:embed Atlas Atlas/.leaf/views.yaml
var Atlas embed.FS

//go:embed Workspace Workspace/.leaf/views.yaml Workspace/.leaf/workflows.yaml
var Workspace embed.FS

//go:embed research research/.leaf/views.yaml
var Research embed.FS

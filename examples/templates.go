// Package examples embeds a pristine copy for each desktop sample vault.
package examples

import "embed"

//go:embed Personal Personal/.wuwei/views.yaml
var Personal embed.FS

//go:embed Workspace Workspace/.wuwei/views.yaml Workspace/.wuwei/workflows.yaml
var Workspace embed.FS

//go:embed research research/.wuwei/views.yaml
var Research embed.FS

//go:embed CS329Z CS329Z/.wuwei/views.yaml
var CS329Z embed.FS

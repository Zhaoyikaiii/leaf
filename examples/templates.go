// Package examples embeds a pristine copy for each desktop sample vault.
package examples

import "embed"

//go:embed CS329Z CS329Z/.wuwei/views.yaml
var CS329Z embed.FS

//go:embed Workspace Workspace/.wuwei/views.yaml Workspace/.wuwei/workflows.yaml
var Workspace embed.FS

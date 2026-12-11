//go:build !windows

package index

import "context"

// fsnotify registers each directory on these platforms.
func watchSubtree(context.Context, string, chan<- treeEvent) (<-chan struct{}, error) {
	return nil, nil
}

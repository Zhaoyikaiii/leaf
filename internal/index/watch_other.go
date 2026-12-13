//go:build !windows

package index

import "context"

func watchSubtree(context.Context, string, chan<- treeEvent) (<-chan struct{}, error) {
	return nil, nil
}

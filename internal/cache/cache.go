// Package cache holds small, immutable values for repeated searches.
package cache

import "sync"

// Recent keeps the last 64 inserts. Owners bound entry size and copy values
// before mutation. The zero value is ready to use.
type Recent[K comparable, V any] struct {
	mu      sync.Mutex
	entries [64]struct {
		key   K
		value V
	}
	next int
}

func (c *Recent[K, V]) Get(key K) V {
	c.mu.Lock()
	defer c.mu.Unlock()
	for offset := range c.entries {
		i := (c.next + len(c.entries) - 1 - offset) % len(c.entries)
		if c.entries[i].key == key {
			return c.entries[i].value
		}
	}
	var zero V
	return zero
}

func (c *Recent[K, V]) Put(key K, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[c.next].key, c.entries[c.next].value = key, value
	c.next = (c.next + 1) % len(c.entries)
}

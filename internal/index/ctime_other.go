//go:build !darwin && !linux

package index

import "os"

// Platforms without a portable change timestamp verify file contents.
func changeTime(os.FileInfo) int64 { return 0 }

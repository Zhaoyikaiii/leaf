//go:build !darwin

package index

import (
	"io/fs"
	"os"
)

func schemaWalkFS(root *os.Root) fs.FS { return root.FS() }

func openRootFD(_ string) int { return -1 }
func closeRootFD(_ int)       {}
func scanDirFastAt(_ int, _, abs string, fn func([]byte, fileVersion, uint8)) error {
	return scanDirFast(abs, fn)
}
func scanDirFast(dirPath string, fn func([]byte, fileVersion, uint8)) error {
	entries, err := os.ReadDir(dirPath)
	for _, e := range entries {
		var v fileVersion
		k := iff[uint8](e.Type().IsRegular(), 1, iff[uint8](e.IsDir(), 2, 0))
		if k != 0 {
			if info, err := e.Info(); err == nil {
				v = versionOf(info)
			}
		}
		fn([]byte(e.Name()), v, k)
	}
	return err
}
func readDirFast(dirPath string, dst []fastDirent) ([]fastDirent, error) {
	out := dst[:0]
	err := scanDirFast(dirPath, func(nb []byte, v fileVersion, k uint8) { out = append(out, fastDirent{string(nb), v, k}) })
	return out, err
}

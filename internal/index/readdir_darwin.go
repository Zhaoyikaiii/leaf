//go:build darwin

package index

import (
	"cmp"
	"encoding/binary"
	"io/fs"
	"os"
	"path"
	"slices"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

var (
	attrBufPool = sync.Pool{New: func() any { return new([64 << 10]byte) }}
	bulkAttr    = unix.Attrlist{
		Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr:  unix.ATTR_CMN_RETURNED_ATTRS | unix.ATTR_CMN_NAME | unix.ATTR_CMN_OBJTYPE | unix.ATTR_CMN_MODTIME | unix.ATTR_CMN_CHGTIME,
		Fileattr:    unix.ATTR_FILE_DATALENGTH,
	}
)

func changeTime(info os.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ctimespec.Nano()
	}
	return 0
}
func openRootFD(dirPath string) int {
	fd, err := unix.Open(dirPath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	return iff(err == nil, fd, unix.AT_FDCWD)
}
func closeRootFD(fd int) {
	if fd >= 0 {
		_ = unix.Close(fd)
	}
}
func scanDirFast(dirPath string, fn func([]byte, fileVersion, uint8)) error {
	return scanDirFastAt(unix.AT_FDCWD, dirPath, dirPath, fn)
}
func scanDirFastAt(baseFD int, relPath, errPath string, fn func([]byte, fileVersion, uint8)) error {
	fd, err := unix.Openat(baseFD, relPath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return &os.PathError{Op: "open", Path: errPath, Err: err}
	}
	defer unix.Close(fd)
	return scanDirFD(fd, errPath, bulkAttr, fn)
}

// WalkDir on os.Root can stat every Markdown file. Bulk-read names and
// types, then ask the rooted filesystem only about directories and schemas.
type schemaFS struct {
	fs.FS
	root *os.Root
}

func schemaWalkFS(root *os.Root) fs.FS { return schemaFS{root.FS(), root} }

func (s schemaFS) ReadDir(dir string) ([]fs.DirEntry, error) {
	f, err := s.root.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	attr := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr: unix.ATTR_CMN_RETURNED_ATTRS | unix.ATTR_CMN_NAME | unix.ATTR_CMN_OBJTYPE}
	var entries []fs.DirEntry
	var statErr error
	err = scanDirFD(int(f.Fd()), dir, attr, func(name []byte, _ fileVersion, kind uint8) {
		if statErr != nil || (kind != 2 && string(name) != schemaFilename) {
			return
		}
		info, err := s.root.Lstat(path.Join(dir, string(name)))
		if err != nil {
			statErr = err
			return
		}
		entries = append(entries, fs.FileInfoToDirEntry(info))
	})
	if err != nil || statErr != nil {
		return fs.ReadDir(s.FS, dir)
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
	return entries, nil
}

func scanDirFD(fd int, errPath string, al unix.Attrlist, fn func([]byte, fileVersion, uint8)) error {
	buf := attrBufPool.Get().(*[64 << 10]byte)
	defer attrBufPool.Put(buf)
	for {
		n, _, errno := unix.Syscall6(unix.SYS_GETATTRLISTBULK, uintptr(fd), uintptr(unsafe.Pointer(&al)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), unix.FSOPT_NOFOLLOW, 0)
		if errno == unix.EINTR {
			continue
		}
		if errno != 0 || n == 0 {
			return iff[error](errno != 0, &os.PathError{Op: "getattrlistbulk", Path: errPath, Err: errno}, nil)
		}
		raw := buf[:]
		for rem := n; rem > 0 && len(raw) >= 24; rem-- {
			recLen := int(binary.LittleEndian.Uint32(raw))
			if recLen < 24 || recLen > len(raw) {
				return &os.PathError{Op: "getattrlistbulk", Path: errPath, Err: unix.EIO}
			}
			rec := raw[:recLen]
			raw = raw[recLen:]
			cmn, fl, p := binary.LittleEndian.Uint32(rec[4:]), binary.LittleEndian.Uint32(rec[16:]), rec[24:]
			if cmn&unix.ATTR_CMN_OBJTYPE == 0 || cmn&unix.ATTR_CMN_NAME == 0 {
				return &os.PathError{Op: "getattrlistbulk", Path: errPath, Err: unix.EIO}
			}
			var nb []byte
			if cmn&unix.ATTR_CMN_NAME != 0 && len(p) >= 8 {
				off, ln := int(int32(binary.LittleEndian.Uint32(p))), int(binary.LittleEndian.Uint32(p[4:]))
				if off >= 0 && ln > 0 && off+ln <= len(p) {
					for nb = p[off : off+ln]; len(nb) > 0 && nb[len(nb)-1] == 0; nb = nb[:len(nb)-1] {
					}
				}
				p = p[8:]
			}
			var obj uint32
			if cmn&unix.ATTR_CMN_OBJTYPE != 0 && len(p) >= 4 {
				obj, p = binary.LittleEndian.Uint32(p), p[4:]
			}
			var v fileVersion
			if cmn&unix.ATTR_CMN_MODTIME != 0 && len(p) >= 16 {
				v.mtimeNsec, p = int64(binary.LittleEndian.Uint64(p))*1e9+int64(binary.LittleEndian.Uint64(p[8:])), p[16:]
			}
			if cmn&unix.ATTR_CMN_CHGTIME != 0 && len(p) >= 16 {
				v.ctimeNsec, p = int64(binary.LittleEndian.Uint64(p))*1e9+int64(binary.LittleEndian.Uint64(p[8:])), p[16:]
			}
			if fl&unix.ATTR_FILE_DATALENGTH != 0 && len(p) >= 8 {
				v.size = int64(binary.LittleEndian.Uint64(p))
			}
			if len(nb) > 0 && !(nb[0] == '.' && (len(nb) == 1 || (len(nb) == 2 && nb[1] == '.'))) {
				fn(nb, v, iff(obj == 1 || obj == 2, uint8(obj), 0))
			}
		}
	}
}
func readDirFast(dirPath string, dst []fastDirent) ([]fastDirent, error) {
	out, sorted := dst[:0], true
	err := scanDirFast(dirPath, func(nb []byte, v fileVersion, kind uint8) {
		name := string(nb)
		sorted = sorted && (len(out) == 0 || out[len(out)-1].name <= name)
		out = append(out, fastDirent{name, v, kind})
	})
	if err == nil && !sorted {
		slices.SortFunc(out, func(a, b fastDirent) int { return cmp.Compare(a.name, b.name) })
	}
	return out, err
}

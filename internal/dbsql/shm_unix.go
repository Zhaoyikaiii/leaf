//go:build darwin || linux

package dbsql

import (
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var procStamps sync.Map

type SHM struct {
	path string
	proc *atomic.Uint64
	mu   sync.Mutex
	ptr  atomic.Pointer[byte]
	buf  []byte
}

func OpenSHM(absPath string) *SHM {
	if absPath == "" {
		return &SHM{proc: &atomic.Uint64{}}
	}
	v, _ := procStamps.LoadOrStore(absPath, &atomic.Uint64{})
	s := &SHM{path: absPath + "-shm", proc: v.(*atomic.Uint64)}
	s.tryMap()
	return s
}
func (s *SHM) Bump()          { s.proc.Add(1) }
func (s *SHM) IsMemory() bool { return s.path == "" }
func (s *SHM) tryMap() *byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.ptr.Load(); p != nil {
		return p
	}
	if s.path == "" {
		return nil
	}
	f, err := os.Open(s.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.Size() < 96 {
		return nil
	}
	b, err := syscall.Mmap(int(f.Fd()), 0, 96, syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil || len(b) < 96 {
		return nil
	}
	s.buf = b
	s.ptr.Store(&b[0])
	return &b[0]
}
func (s *SHM) Stamp() ([3]uint64, bool) {
	p := s.proc.Load()
	if s.path == "" {
		return [3]uint64{p}, true
	}
	base := s.ptr.Load()
	if base == nil {
		if base = s.tryMap(); base == nil {
			return [3]uint64{}, false
		}
	}
	u32 := func(off uintptr) uint32 {
		return atomic.LoadUint32((*uint32)(unsafe.Add(unsafe.Pointer(base), off)))
	}
	a1 := uint64(u32(8))<<32 | uint64(u32(16))
	b1 := uint64(u32(32))<<32 | uint64(u32(36))
	a2 := uint64(u32(56))<<32 | uint64(u32(64))
	b2 := uint64(u32(80))<<32 | uint64(u32(84))
	if a1 != a2 || b1 != b2 {
		return [3]uint64{}, false
	}
	return [3]uint64{p, a1, b1}, true
}
func (s *SHM) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.buf != nil {
		s.ptr.Store(nil)
		_ = syscall.Munmap(s.buf)
		s.buf = nil
	}
}

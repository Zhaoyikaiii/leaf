//go:build !darwin && !linux

package dbsql

import (
	"sync"
	"sync/atomic"
)

var procStamps sync.Map

type SHM struct {
	mem  bool
	proc *atomic.Uint64
}

func OpenSHM(absPath string) *SHM {
	if absPath == "" {
		return &SHM{mem: true, proc: &atomic.Uint64{}}
	}
	v, _ := procStamps.LoadOrStore(absPath, &atomic.Uint64{})
	return &SHM{proc: v.(*atomic.Uint64)}
}
func (s *SHM) Bump()          { s.proc.Add(1) }
func (s *SHM) IsMemory() bool { return s.mem }
func (s *SHM) Close()         {}
func (s *SHM) Stamp() ([3]uint64, bool) {
	if s.mem {
		return [3]uint64{s.proc.Load()}, true
	}
	return [3]uint64{}, false
}

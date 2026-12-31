package core

import (
	"syscall"
	"unsafe"
)

var memoryStatus = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func memoryBudget() (uint64, bool) {
	var m struct {
		Length, Load                                                    uint32
		Total, Free, Commit, CommitFree, Virtual, VirtualFree, Extended uint64
	}
	m.Length = uint32(unsafe.Sizeof(m))
	ok, _, _ := memoryStatus.Call(uintptr(unsafe.Pointer(&m)))
	if ok == 0 {
		return 0, false
	}
	return min(m.Free, m.CommitFree) >> 20, m.Load >= 92 || m.CommitFree < 1<<30
}

var processMemory = syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

func processStats(v object) {
	var m struct {
		Size, Faults  uint32
		Peak, Working uintptr
		Other         [6]uintptr
	}
	m.Size = uint32(unsafe.Sizeof(m))
	if processMemory.Find() == nil {
		if ok, _, _ := processMemory.Call(^uintptr(0), uintptr(unsafe.Pointer(&m)), uintptr(m.Size)); ok != 0 {
			v["rssMiB"] = m.Working >> 20
		}
	}
}

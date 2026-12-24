// SPDX-License-Identifier: Apache-2.0

//go:build windows

package shm

import (
	"errors"
	"syscall"
	"unsafe"
)

// Read-only, existing maps only: OpenFileMappingW never creates a map, and the
// view is FILE_MAP_READ. SimTap never opens the game's process.
const fileMapRead = 0x0004

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procOpenFileMapping = kernel32.NewProc("OpenFileMappingW")
	procVirtualQuery    = kernel32.NewProc("VirtualQuery")
)

type memoryBasicInformation struct {
	BaseAddress       uintptr
	AllocationBase    uintptr
	AllocationProtect uint32
	PartitionID       uint16
	RegionSize        uintptr
	State             uint32
	Protect           uint32
	Type              uint32
}

type winMap struct {
	h    syscall.Handle
	addr uintptr
	view []byte
}

// Size is the size of the mapped view.
//
// The size of the region VirtualQuery reported for the view.
//
// Returns:
//   - int: the size in bytes.
func (m *winMap) Size() int { return len(m.view) }

// ReadAt copies bytes from the game's map.
//
// The view is read-only memory; this copies out of it and never writes to it.
//
// Parameters:
//   - dst ([]byte): where to copy.
//   - off (int): the offset.
//
// Returns:
//   - error: an error if the range is outside the map, otherwise nil.
func (m *winMap) ReadAt(dst []byte, off int) error {
	if off < 0 || off+len(dst) > len(m.view) {
		return errors.New("read outside the map")
	}
	copy(dst, m.view[off:off+len(dst)])
	return nil
}

// Close unmaps the view and closes the handle.
//
// Calling it twice is safe.
//
// Returns:
//   - error: always nil.
//
// Side effects: releases the view.
func (m *winMap) Close() error {
	if m.addr != 0 {
		syscall.UnmapViewOfFile(m.addr)
		m.addr, m.view = 0, nil
	}
	if m.h != 0 {
		syscall.CloseHandle(m.h)
		m.h = 0
	}
	return nil
}

// OpenWindows opens an existing map for reading.
//
// OpenFileMappingW never creates a map and the view is FILE_MAP_READ: SimTap
// cannot change the game's memory. The size comes from VirtualQuery.
//
// Parameters:
//   - name (string): the map name, for example "LMU_Data".
//
// Returns:
//   - Mapping: the read-only map, or nil when it does not exist.
//   - error: an error if the name is invalid, otherwise nil.
func OpenWindows(name string) (Mapping, error) {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	r, _, _ := procOpenFileMapping.Call(fileMapRead, 0, uintptr(unsafe.Pointer(n)))
	if r == 0 {
		return nil, nil
	}
	h := syscall.Handle(r)
	addr, err := syscall.MapViewOfFile(h, fileMapRead, 0, 0, 0)
	if err != nil || addr == 0 {
		syscall.CloseHandle(h)
		return nil, nil
	}
	var mbi memoryBasicInformation
	q, _, _ := procVirtualQuery.Call(addr, uintptr(unsafe.Pointer(&mbi)), unsafe.Sizeof(mbi))
	if q == 0 || mbi.RegionSize == 0 {
		syscall.UnmapViewOfFile(addr)
		syscall.CloseHandle(h)
		return nil, nil
	}
	base := *(*unsafe.Pointer)(unsafe.Pointer(&addr)) // the view the system mapped for us
	view := unsafe.Slice((*byte)(base), int(mbi.RegionSize))
	return &winMap{h: h, addr: addr, view: view}, nil
}

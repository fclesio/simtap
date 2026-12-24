// SPDX-License-Identifier: Apache-2.0

//go:build windows

package lmu

import (
	"encoding/binary"
	"fmt"
	"syscall"
	"unsafe"
)

var (
	version            = syscall.NewLazyDLL("version.dll")
	procGetInfoSize    = version.NewProc("GetFileVersionInfoSizeW")
	procGetInfo        = version.NewProc("GetFileVersionInfoW")
	procVerQueryValueW = version.NewProc("VerQueryValueW")
)

// exeVersion reads the file version of an executable.
//
// It reads the VERSIONINFO resource (read only): major.minor.build.revision.
//
// Parameters:
//   - path (string): the executable.
//
// Returns:
//   - string: the version, or "" when it cannot be read.
func exeVersion(path string) string {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	n, _, _ := procGetInfoSize.Call(uintptr(unsafe.Pointer(p)), 0)
	if n == 0 {
		return ""
	}
	buf := make([]byte, n)
	if r, _, _ := procGetInfo.Call(uintptr(unsafe.Pointer(p)), 0, n, uintptr(unsafe.Pointer(&buf[0]))); r == 0 {
		return ""
	}
	root, _ := syscall.UTF16PtrFromString(`\`)
	var info uintptr
	var ln uint32
	if r, _, _ := procVerQueryValueW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(root)),
		uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&ln))); r == 0 || info == 0 || ln < 16 {
		return ""
	}
	// VS_FIXEDFILEINFO (inside buf): dwFileVersionMS at 8, dwFileVersionLS at 12
	off := int(info - uintptr(unsafe.Pointer(&buf[0])))
	if off < 0 || off+16 > len(buf) {
		return ""
	}
	ms := binary.LittleEndian.Uint32(buf[off+8:])
	ls := binary.LittleEndian.Uint32(buf[off+12:])
	return fmt.Sprintf("%d.%d.%d.%d", ms>>16, ms&0xFFFF, ls>>16, ls&0xFFFF)
}

// steamFromRegistry reads where Steam is installed.
//
// HKCU\Software\Valve\Steam\SteamPath, opened read-only.
//
// Returns:
//   - string: the Steam folder, or "" when the key is missing.
func steamFromRegistry() string {
	var k syscall.Handle
	sub, _ := syscall.UTF16PtrFromString(`Software\Valve\Steam`)
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, sub, 0, syscall.KEY_READ, &k) != nil {
		return ""
	}
	defer syscall.RegCloseKey(k)
	name, _ := syscall.UTF16PtrFromString("SteamPath")
	var typ, n uint32
	if syscall.RegQueryValueEx(k, name, nil, &typ, nil, &n) != nil || n == 0 {
		return ""
	}
	buf := make([]uint16, n/2+1)
	if syscall.RegQueryValueEx(k, name, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

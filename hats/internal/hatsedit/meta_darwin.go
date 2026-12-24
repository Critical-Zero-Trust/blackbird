//go:build darwin

package hatsedit

import (
	"encoding/binary"
	"os"
	"syscall"
	"unsafe"
)

// lockedFlags returns the file flags that make a file immutable or append-only (user or
// system); a file with them cannot be replaced, and its clone could not be removed.
func lockedFlags(fi os.FileInfo) uint32 {
	const ufImmutable, ufAppend, sfImmutable, sfAppend = 0x2, 0x4, 0x20000, 0x40000
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Flags & (ufImmutable | ufAppend | sfImmutable | sfAppend)
	}
	return 0
}

type attrlist struct {
	bitmapcount uint16
	reserved    uint16
	commonattr  uint32
	volattr     uint32
	dirattr     uint32
	fileattr    uint32
	forkattr    uint32
}

// fileACL reports whether the file has an access list and whether it holds a deny entry,
// through getattrlist(ATTR_CMN_EXTENDED_SECURITY) (a raw syscall, no cgo). If the answer
// cannot be had it says "no list" with an error.
func fileACL(path string) (has, deny bool, err error) {
	const sysGetattrlist, attrCmnExtendedSecurity, kautheDeny = 220, 0x00400000, 2
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return false, false, err
	}
	al := attrlist{bitmapcount: 5, commonattr: attrCmnExtendedSecurity}
	buf := make([]byte, 16384)
	_, _, e := syscall.Syscall6(sysGetattrlist, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&al)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	if e != 0 {
		return false, false, e
	}
	le := binary.LittleEndian
	total := int(le.Uint32(buf))
	if total < 12 || total > len(buf) {
		return false, false, syscall.EINVAL
	}
	off, n := int(int32(le.Uint32(buf[4:]))), int(le.Uint32(buf[8:]))
	if n == 0 {
		return false, false, nil
	}
	start := 4 + off // the offset counts from the reference itself
	if start < 0 || start+n > total || n < 44 {
		return true, true, syscall.EINVAL // unreadable list: treat as one that may deny
	}
	blob := buf[start : start+n]
	// kauth_filesec: magic, owner guid, group guid, then kauth_acl: entrycount, flags, entries of
	// (guid 16, flags 4, rights 4).
	count := int(le.Uint32(blob[36:]))
	if count < 0 || 44+count*24 > len(blob) {
		return true, true, syscall.EINVAL
	}
	for i := 0; i < count; i++ {
		if le.Uint32(blob[44+i*24+16:])&0xf == kautheDeny {
			return true, true, nil
		}
	}
	return count > 0, false, nil
}

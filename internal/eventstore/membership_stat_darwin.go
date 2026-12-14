//go:build darwin

package eventstore

import (
	"encoding/binary"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	sealedBulkCommon = unix.ATTR_CMN_RETURNED_ATTRS | unix.ATTR_CMN_ERROR | unix.ATTR_CMN_NAME | unix.ATTR_CMN_OBJTYPE | unix.ATTR_CMN_MODTIME | unix.ATTR_CMN_FLAGS
	sealedBulkVREG   = 1
)

var sealedReadBulk = func(dir *os.File, buf []byte) (int, error) {
	attrs := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: sealedBulkCommon, Fileattr: unix.ATTR_FILE_DATALENGTH}
	n, _, errno := syscall.Syscall6(unix.SYS_GETATTRLISTBULK, dir.Fd(), uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0)
	runtime.KeepAlive(dir)
	runtime.KeepAlive(attrs)
	runtime.KeepAlive(buf)
	if errno != 0 {
		return 0, errno
	}
	return int(n), nil
}

func bulkSegmentStats(dir string) map[string]sealedStat {
	opened, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer opened.Close()
	buf := make([]byte, 128<<10)
	out := make(map[string]sealedStat)
	for {
		n, err := sealedReadBulk(opened, buf)
		if err != nil {
			return nil
		}
		if n == 0 {
			return out
		}
		if !decodeSealedBulk(buf, n, out) {
			return nil
		}
	}
}

func decodeSealedBulk(buf []byte, count int, out map[string]sealedStat) bool {
	u32 := func(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
	u64 := func(b []byte) int64 { return int64(binary.LittleEndian.Uint64(b)) }
	for i := 0; i < count; i++ {
		if len(buf) < 4 {
			return false
		}
		size := int(u32(buf))
		if size < 24 || size > len(buf) {
			return false
		}
		rec := buf[:size]
		buf = buf[size:]
		common, file := u32(rec[4:]), u32(rec[16:])
		if common&^uint32(sealedBulkCommon) != 0 || file&^uint32(unix.ATTR_FILE_DATALENGTH) != 0 || u32(rec[8:]) != 0 || u32(rec[12:]) != 0 || u32(rec[20:]) != 0 {
			return false
		}
		at := 24
		take := func(n int) []byte {
			if at+n > len(rec) {
				return nil
			}
			field := rec[at : at+n]
			at += n
			return field
		}
		failed := false
		if common&unix.ATTR_CMN_ERROR != 0 {
			field := take(4)
			if field == nil {
				return false
			}
			failed = u32(field) != 0
		}
		if common&unix.ATTR_CMN_NAME == 0 {
			return false
		}
		nameRef := take(8)
		if nameRef == nil {
			return false
		}
		start := at - 8 + int(int32(u32(nameRef)))
		length := int(u32(nameRef[4:]))
		if length < 2 || start < at || start > len(rec) || length > len(rec)-start || rec[start+length-1] != 0 {
			return false
		}
		name := string(rec[start : start+length-1])
		var objType, flags uint32
		var stat sealedStat
		if common&unix.ATTR_CMN_OBJTYPE != 0 {
			field := take(4)
			if field == nil {
				return false
			}
			objType = u32(field)
		}
		if common&unix.ATTR_CMN_MODTIME != 0 {
			field := take(16)
			if field == nil {
				return false
			}
			sec, nsec := u64(field), u64(field[8:])
			if nsec < 0 || nsec >= 1e9 {
				return false
			}
			stat.modNano = sec*1e9 + nsec
		}
		if common&unix.ATTR_CMN_FLAGS != 0 {
			field := take(4)
			if field == nil {
				return false
			}
			flags = u32(field)
		}
		if file&unix.ATTR_FILE_DATALENGTH != 0 {
			field := take(8)
			if field == nil {
				return false
			}
			stat.size = u64(field)
		}
		required := uint32(sealedBulkCommon &^ unix.ATTR_CMN_ERROR)
		complete := common&required == required && file&unix.ATTR_FILE_DATALENGTH != 0
		if failed || !complete || objType != sealedBulkVREG || flags&unix.UF_COMPRESSED != 0 || stat.size < 0 {
			continue
		}
		out[name] = stat
	}
	return true
}

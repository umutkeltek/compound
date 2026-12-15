package authority

import (
	"os"

	"golang.org/x/sys/unix"
)

const retirementLinuxImmutableFlag = 0x10

func sealRetirementStoredCopyOnDisk(path string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	flags, err := unix.IoctlGetUint32(int(file.Fd()), unix.FS_IOC_GETFLAGS)
	if err != nil {
		return false, nil
	}
	if err := unix.IoctlSetPointerInt(int(file.Fd()), unix.FS_IOC_SETFLAGS, int(flags|retirementLinuxImmutableFlag)); err != nil {
		return false, nil
	}
	return true, nil
}

func retirementStoredCopyImmutable(path string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	flags, err := unix.IoctlGetUint32(int(file.Fd()), unix.FS_IOC_GETFLAGS)
	if err != nil {
		return false, nil
	}
	return flags&retirementLinuxImmutableFlag != 0, nil
}

func retirementSameDevice(a, b string) (bool, error) {
	var left, right unix.Stat_t
	if err := unix.Stat(a, &left); err != nil {
		return false, err
	}
	if err := unix.Stat(b, &right); err != nil {
		return false, err
	}
	return left.Dev == right.Dev, nil
}

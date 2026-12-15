package authority

import "golang.org/x/sys/unix"

func sealRetirementStoredCopyOnDisk(path string) (bool, error) {
	if err := unix.Chflags(path, unix.UF_IMMUTABLE); err != nil {
		return false, err
	}
	return true, nil
}

func retirementStoredCopyImmutable(path string) (bool, error) {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return false, err
	}
	return stat.Flags&unix.UF_IMMUTABLE != 0, nil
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

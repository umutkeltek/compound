package authority

import "golang.org/x/sys/unix"

func unsealRetirementStoredCopyForTest(path string) error {
	return unix.Chflags(path, 0)
}

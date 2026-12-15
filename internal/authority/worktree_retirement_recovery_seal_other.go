//go:build !darwin && !linux

package authority

import "os"

func sealRetirementStoredCopyOnDisk(string) (bool, error) {
	return false, nil
}

func retirementStoredCopyImmutable(path string) (bool, error) {
	_, err := os.Lstat(path)
	return false, err
}

func retirementSameDevice(string, string) (bool, error) {
	return false, nil
}

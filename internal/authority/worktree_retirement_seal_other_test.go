//go:build !darwin && !linux

package authority

func unsealRetirementStoredCopyForTest(string) error {
	return nil
}

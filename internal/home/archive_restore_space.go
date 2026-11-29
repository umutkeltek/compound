package home

import (
	"fmt"
	"os"
)

// restoreBlockAllowance is the room a restore reserves per file beyond its
// bytes: on the target volume even a tiny file takes a whole block.
const restoreBlockAllowance int64 = 4 << 10

// restoreFreeBytes reports the bytes the invoking user may still write on the
// volume that holds dir; known is false where the platform cannot say.
var restoreFreeBytes = volumeFreeBytes

// requireRestoreRoom refuses a restore before it allocates staging when the
// target volume cannot hold the archive's expanded contents. A home that
// unpacks to more than the volume holds would otherwise fail hours into
// extraction and leave a partial staging tree behind.
func requireRestoreRoom(parent *os.File, parentPath string, contents VerifyReport) error {
	need := contents.Bytes + contents.BlobBytes + int64(contents.Files+contents.Blobs)*restoreBlockAllowance
	free, known, err := restoreFreeBytes(parent)
	if err != nil {
		return fmt.Errorf("read free space of restore target volume %s: %w", parentPath, err)
	}
	if !known || free >= need {
		return nil
	}
	return fmt.Errorf("restore needs %d bytes on the volume of %s (%d expanded bytes plus %d per file for %d files) but it has %d free; choose a target on a larger volume",
		need, parentPath, contents.Bytes, restoreBlockAllowance, contents.Files, free)
}

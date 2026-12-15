package main

import (
	"compound/internal/home"
	"errors"
	"fmt"
	"os"
	"time"
)

func restoreHomeArchive(archivePath, targetPath string, args []string, now time.Time) (home.RestoreReport, error) {
	if hasFlag(args, "--resume-stage") {
		return home.ResumeRestoreArchive(archivePath, valueFlag(args, "--resume-stage"), targetPath, now)
	}
	if store := valueFlag(args, "--blob-store"); store != "" {
		return home.RestoreArchiveWithBlobStore(archivePath, targetPath, store, now)
	}
	return home.RestoreArchive(archivePath, targetPath, now)
}

func printHomeRestoreResumeEvidence(r home.RestoreReport) {
	if r.RevalidatedStage != "" {
		fmt.Printf("- revalidated_stage: %s\n- archive_sha256: %s\n- stage_identity: %s\n- stage_owner_uid: %d\n", r.RevalidatedStage, r.ArchiveSHA256, r.StageIdentity, r.StageOwnerUID)
	}
}

func writeNewFile(path string, data []byte) error {
	f, err := home.OpenOutputFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	return f.Close()
}

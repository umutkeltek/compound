package activity

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func spoolCursorKey(path string) (string, error) {
	parent, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	key := sha256.Sum256([]byte(resolved))
	return "spool:" + hex.EncodeToString(key[:]) + ":" + filepath.Base(path), nil
}

func readSpoolGeneration(path string, cursor FileCursor) (FileCursor, []byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return FileCursor{}, nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return FileCursor{}, nil, err
	}
	if !info.Mode().IsRegular() || cursor.Offset < 0 {
		return FileCursor{}, nil, fmt.Errorf("invalid activity spool file or cursor: %s", path)
	}
	hash := sha256.New()
	if cursor.Offset > info.Size() {
		cursor = FileCursor{}
	}
	if _, err := io.CopyN(hash, io.NewSectionReader(file, 0, cursor.Offset), cursor.Offset); err != nil {
		return FileCursor{}, nil, err
	}
	if cursor.PrefixSHA256 != "" && cursor.PrefixSHA256 != hex.EncodeToString(hash.Sum(nil)) {
		cursor = FileCursor{}
		hash.Reset()
	}
	readLength := info.Size() - cursor.Offset
	if readLength > ByteCapBytes {
		return FileCursor{}, nil, fmt.Errorf("activity spool input exceeds the per-file read budget: %s", path)
	}
	body, err := io.ReadAll(io.NewSectionReader(file, cursor.Offset, readLength))
	if err != nil {
		return FileCursor{}, nil, err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return FileCursor{}, nil, err
	}
	if !os.SameFile(info, current) || current.Size() < info.Size() || int64(len(body)) != readLength {
		return FileCursor{}, nil, fmt.Errorf("activity spool generation changed during read: %s", path)
	}
	end := bytes.LastIndexByte(body, '\n') + 1
	complete := body[:end]
	if _, err := hash.Write(complete); err != nil {
		return FileCursor{}, nil, err
	}
	cursor.Offset += int64(end)
	cursor.PrefixSHA256 = hex.EncodeToString(hash.Sum(nil))
	return cursor, complete, nil
}

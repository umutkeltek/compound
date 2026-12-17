package arch

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	numparse "strconv"
	"strings"
	"time"
)

func walkIndexBlobs(root string, visit func(string, []byte)) error {
	entries, err := gitSourceFiles(root, "--stage")
	if err != nil {
		return fmt.Errorf("git ls-files: %w", err)
	}
	type blob struct{ path, oid string }
	blobs := make([]blob, 0, len(entries))
	var requests strings.Builder
	for _, entry := range entries {
		meta, path, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || path == "" || len(fields) != 3 || fields[2] != "0" || fields[0] == "160000" {
			return fmt.Errorf("invalid, unmerged or submodule index entry: %q", entry)
		}
		blobs = append(blobs, blob{path, fields[1]})
		requests.WriteString(fields[1] + "\n")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "--no-replace-objects", "cat-file", "--batch")
	cmd.Env = gitSourceEnumerationEnv()
	cmd.Stdin = strings.NewReader(requests.String())
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	r := bufio.NewReader(pipe)
	for _, item := range blobs {
		data, err := readIndexBlob(r, item.oid)
		if err != nil {
			cancel()
			cmd.Wait()
			return fmt.Errorf("%s: %w", item.path, err)
		}
		visit(item.path, data)
	}
	return cmd.Wait()
}

func readIndexBlob(r *bufio.Reader, oid string) ([]byte, error) {
	header, err := r.ReadString('\n')
	if err != nil {
		return nil, fmt.Errorf("cannot read index blob %s: %w", oid, err)
	}
	size, valid := strings.CutPrefix(header, oid+" blob ")
	n, err := numparse.Atoi(strings.TrimSuffix(size, "\n"))
	if !valid || err != nil || n < 0 {
		return nil, fmt.Errorf("cannot read index blob %s: %q", oid, header)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, fmt.Errorf("incomplete index blob %s: %w", oid, err)
	}
	if sep, err := r.ReadByte(); err != nil || sep != '\n' {
		return nil, fmt.Errorf("missing separator after index blob %s", oid)
	}
	return data, nil
}

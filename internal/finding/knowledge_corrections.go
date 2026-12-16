package finding

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const knowledgeCorrectionsRelPath = "indexes/finding-knowledge-corrections.json"

type knowledgeCorrections map[string]string

func knowledgeCorrectionsPath(homePath string) string {
	return filepath.Join(homePath, filepath.FromSlash(knowledgeCorrectionsRelPath))
}

type knowledgeIndexCoverage struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
	Bytes  int64  `json:"bytes"`
}

type knowledgeCorrectionProjection struct {
	Coverage    knowledgeIndexCoverage `json:"index"`
	Corrections knowledgeCorrections   `json:"corrections"`
}

func coverageOf(info os.FileInfo) knowledgeIndexCoverage {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return knowledgeIndexCoverage{}
	}
	return knowledgeIndexCoverage{Device: uint64(stat.Dev), Inode: uint64(stat.Ino), Bytes: info.Size()}
}

func (covered knowledgeIndexCoverage) prefixOf(index knowledgeIndexCoverage) bool {
	return covered.Inode != 0 && covered.Inode == index.Inode && covered.Device == index.Device &&
		covered.Bytes >= 0 && covered.Bytes <= index.Bytes
}

func (c knowledgeCorrections) add(row KnowledgeEntry) bool {
	target := strings.TrimSpace(row.Supersedes)
	if !findingIDForm.MatchString(target) || !findingIDForm.MatchString(row.ID) ||
		row.ID == target || c[target] >= row.ID {
		return false
	}
	c[target] = row.ID
	return true
}

func readKnowledgeCorrections(homePath string) (knowledgeCorrectionProjection, bool, error) {
	return readKnowledgeCorrectionsContext(context.Background(), homePath)
}

func readKnowledgeCorrectionsContext(ctx context.Context, homePath string) (knowledgeCorrectionProjection, bool, error) {
	data, exists, err := readRegularCappedContext(ctx, knowledgeCorrectionsPath(homePath), knowledgeCorrectionsRelPath, 1<<62, false)
	if err != nil || !exists {
		return knowledgeCorrectionProjection{}, exists, err
	}
	var projection knowledgeCorrectionProjection
	if json.Unmarshal(data, &projection) != nil || projection.Corrections == nil ||
		projection.Coverage.Inode == 0 || projection.Coverage.Bytes < 0 {
		return knowledgeCorrectionProjection{}, true, fmt.Errorf("%s is not a correction map", knowledgeCorrectionsRelPath)
	}
	for target, correction := range projection.Corrections {
		if err := ctx.Err(); err != nil {
			return knowledgeCorrectionProjection{}, true, err
		}
		if !findingIDForm.MatchString(target) || !findingIDForm.MatchString(correction) || target == correction {
			return knowledgeCorrectionProjection{}, true, fmt.Errorf("%s contains an invalid correction", knowledgeCorrectionsRelPath)
		}
	}
	return projection, true, nil
}

func writeKnowledgeCorrections(homePath string, projection knowledgeCorrectionProjection) error {
	data, err := json.Marshal(projection)
	if err != nil {
		return err
	}
	return publishKnowledgeFile(knowledgeCorrectionsPath(homePath), data)
}

func projectKnowledgeCorrection(homePath string, row KnowledgeEntry) error {
	if row.Supersedes == "" {
		return nil
	}
	projection, exists, err := readKnowledgeCorrections(homePath)
	if err != nil || !exists {
		return nil
	}
	if !projection.Corrections.add(row) {
		return nil
	}
	return writeKnowledgeCorrections(homePath, projection)
}

func recallKnowledgeCorrections(ctx context.Context, homePath string, cat FacetCatalog) (knowledgeCorrections, []string) {
	if ctx.Err() != nil || strings.TrimSpace(homePath) == "" {
		return nil, nil
	}
	projection, _, err := readKnowledgeCorrectionsContext(ctx, homePath)
	if ctx.Err() != nil {
		return nil, nil
	}
	var problems []string
	if err != nil {
		problems = append(problems, err.Error())
	}
	info, err := os.Lstat(knowledgeIndexPath(homePath))
	if err != nil || !info.Mode().IsRegular() {
		corrections := knowledgeCorrections{}
		for _, id := range projection.Corrections {
			if ctx.Err() != nil {
				return nil, problems
			}
			if row, ok := loadPublishedKnowledge(ctx, homePath, id, cat); ok {
				corrections.add(row)
			}
		}
		return corrections, problems
	}
	index := coverageOf(info)
	if !projection.Coverage.prefixOf(index) {
		projection = knowledgeCorrectionProjection{}
	}
	if projection.Corrections == nil {
		projection.Corrections = knowledgeCorrections{}
	}
	if index.Bytes <= KnowledgeIndexMaxBytes ||
		(projection.Coverage.Inode != 0 && index.Bytes-projection.Coverage.Bytes < KnowledgeIndexMaxBytes) {
		return projection.Corrections, problems
	}
	edges, err := legacyKnowledgeCorrections(ctx, homePath, projection.Coverage, cat)
	if err != nil {
		problems = append(problems, fmt.Sprintf("read older corrections: %v", err))
	}
	if edges == nil {
		edges = knowledgeCorrections{}
	}
	for target, correction := range projection.Corrections {
		if ctx.Err() != nil {
			return nil, problems
		}
		edges[target] = max(edges[target], correction)
	}
	return edges, problems
}

func checkRebuiltKnowledgeCorrections(homePath string, cat FacetCatalog, rebuilt knowledgeCorrections, seen map[string]bool) error {
	previous, _ := recallKnowledgeCorrections(context.Background(), homePath, cat)
	if previous == nil {
		previous = knowledgeCorrections{}
	}
	indexed, _ := LoadKnowledgeIndex(homePath, cat)
	for _, row := range indexed {
		previous.add(row)
	}
	for target, correction := range previous {
		if !seen[target] || !seen[correction] || rebuilt[target] < correction {
			return fmt.Errorf("cannot rebuild the knowledge index: missing previously indexed correction %s of %s", correction, target)
		}
	}
	return nil
}

func legacyKnowledgeCorrections(ctx context.Context, homePath string, covered knowledgeIndexCoverage, cat FacetCatalog) (knowledgeCorrections, error) {
	file, err := os.OpenFile(knowledgeIndexPath(homePath), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", KnowledgeIndexRelPath)
	}
	if covered.prefixOf(coverageOf(opened)) {
		if _, err := file.Seek(covered.Bytes, io.SeekStart); err != nil {
			return nil, err
		}
	}
	corrections := knowledgeCorrections{}
	lines := bufio.NewReaderSize(knowledgeReader{ctx: ctx, Reader: file}, knowledgeLineMaxBytes+1)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw, err := readKnowledgeLine(lines)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return corrections, nil
			}
			return nil, err
		}
		raw = bytes.TrimSpace(raw)
		if len(raw) > knowledgeLineMaxBytes || !bytes.Contains(raw, []byte(`"supersedes"`)) {
			continue
		}
		var row KnowledgeEntry
		if json.Unmarshal(raw, &row) == nil && indexEntryProblem(&row, cat) == "" {
			corrections.add(row)
		}
	}
}

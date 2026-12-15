package product

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"compound/internal/act"
)

const MaxGeneratedAssetBytes = 64 * 1024 * 1024

const maxGeneratorStdout = 64 * 1024

var generatorAllowedBareNames = map[string]bool{}

type MediaGeneratorConfig struct {
	Argv     []string `json:"argv"`
	TimeoutS int      `json:"timeout_s"`
	Kind     string   `json:"kind"`
	Model    string   `json:"model"`
}

type MediaGenerateRequest struct {
	Adapter string
	Prompt  string
	AltText string
	Params  map[string]string
}

const generatorOutputRootPerm = 0o700

type MediaGeneratorRunner interface {
	Run(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error)
}

type generatorAnswer struct {
	Path     string `json:"path"`
	MIMEType string `json:"mime_type"`
}

func GenerateContentDraftMedia(homePath string, req MediaGenerateRequest, runner MediaGeneratorRunner, now time.Time) (ContentDraftMediaInput, error) {
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return ContentDraftMediaInput{}, fmt.Errorf("prompt required: an asset with no prompt cannot be reproduced or compared later")
	}
	name := strings.TrimSpace(req.Adapter)
	cfg, err := LoadMediaGeneratorConfig(homePath, name)
	if err != nil {
		return ContentDraftMediaInput{}, err
	}
	if runner == nil {
		runner = ExecMediaGeneratorRunner{}
	}
	outputRoot, err := os.MkdirTemp("", "compound-generator-")
	if err != nil {
		return ContentDraftMediaInput{}, err
	}
	defer os.RemoveAll(outputRoot)
	if err := os.Chmod(outputRoot, generatorOutputRootPerm); err != nil {
		return ContentDraftMediaInput{}, err
	}
	resolvedRoot, err := filepath.EvalSymlinks(outputRoot)
	if err != nil {
		return ContentDraftMediaInput{}, err
	}
	genRoot, err := os.OpenRoot(resolvedRoot)
	if err != nil {
		return ContentDraftMediaInput{}, err
	}
	defer genRoot.Close()
	payload, err := json.Marshal(map[string]any{
		"kind":       cfg.Kind,
		"model":      cfg.Model,
		"prompt":     prompt,
		"params":     req.Params,
		"output_dir": resolvedRoot,
		"issued_at":  now.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return ContentDraftMediaInput{}, err
	}
	stdout, err := runner.Run(cfg, payload)
	if err != nil {
		return ContentDraftMediaInput{}, fmt.Errorf("generator %q failed: %w", name, err)
	}
	bytesOut, mime, err := readGeneratorAsset(name, genRoot, stdout)
	if err != nil {
		return ContentDraftMediaInput{}, err
	}
	return ContentDraftMediaInput{
		Kind:     cfg.Kind,
		Bytes:    bytesOut,
		MIMEType: mime,
		AltText:  strings.TrimSpace(req.AltText),
		Adapter:  "adapter:" + name,
		Model:    cfg.Model,
		Prompt:   prompt,
		Params:   req.Params,
	}, nil
}

func LoadMediaGeneratorConfig(homePath, name string) (MediaGeneratorConfig, error) {
	homePath = strings.TrimSpace(homePath)
	if homePath == "" {
		return MediaGeneratorConfig{}, fmt.Errorf("COMPOUND_HOME required")
	}
	if name == "" || filepath.Base(name) != name || strings.Contains(name, ".") {
		return MediaGeneratorConfig{}, fmt.Errorf("generator name %q must be a plain name", name)
	}
	path := filepath.Join(homePath, "actuator", "generators", name+".json")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return MediaGeneratorConfig{}, fmt.Errorf("generator %q is not enrolled: no config at %s", name, path)
	}
	if err != nil {
		return MediaGeneratorConfig{}, err
	}
	var cfg MediaGeneratorConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return MediaGeneratorConfig{}, fmt.Errorf("generator %q config: %w", name, err)
	}
	cfg.Kind = strings.ToLower(strings.TrimSpace(cfg.Kind))
	if !contentDraftMediaKinds[cfg.Kind] {
		return MediaGeneratorConfig{}, fmt.Errorf("generator %q declares kind %q, which a draft cannot carry (image|video)", name, cfg.Kind)
	}
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Model == "" {
		return MediaGeneratorConfig{}, fmt.Errorf("generator %q config: model identity required, or its output cannot be attributed", name)
	}
	if err := act.ValidateEnrolledArgv("generator", name, cfg.Argv, generatorAllowedBareNames); err != nil {
		return MediaGeneratorConfig{}, err
	}
	if cfg.TimeoutS <= 0 || cfg.TimeoutS > 3600 {
		return MediaGeneratorConfig{}, fmt.Errorf("generator %q config: timeout_s must be between 1 and 3600", name)
	}
	return cfg, nil
}

func readGeneratorAsset(name string, root *os.Root, stdout []byte) ([]byte, string, error) {
	trimmed := strings.TrimSpace(string(stdout))
	if trimmed == "" {
		return nil, "", fmt.Errorf("generator %q produced no output", name)
	}
	var answer generatorAnswer
	if err := json.Unmarshal([]byte(trimmed), &answer); err != nil {
		return nil, "", fmt.Errorf("generator %q output is not a JSON object naming the asset path: %w", name, err)
	}
	assetPath := strings.TrimSpace(answer.Path)
	if assetPath == "" {
		return nil, "", fmt.Errorf("generator %q output names no asset path", name)
	}
	if filepath.IsAbs(assetPath) {
		return nil, "", fmt.Errorf("generator %q asset path %q must be relative to its output root: absolute paths are refused", name, answer.Path)
	}
	if assetPath != filepath.Clean(assetPath) || assetPath == "." || assetPath == ".." || strings.HasPrefix(assetPath, ".."+string(filepath.Separator)) {
		return nil, "", fmt.Errorf("generator %q asset path %q must be a clean relative path inside its output root", name, answer.Path)
	}
	before, err := root.Lstat(assetPath)
	if err != nil {
		return nil, "", fmt.Errorf("generator %q asset %q is not reachable inside its output root: %w", name, assetPath, err)
	}
	if before.Mode()&os.ModeSymlink != 0 || !before.Mode().IsRegular() {
		return nil, "", fmt.Errorf("generator %q asset %q must be a regular file inside its output root, got %v", name, assetPath, before.Mode().Type())
	}
	f, err := root.Open(assetPath)
	if err != nil {
		return nil, "", fmt.Errorf("generator %q asset %q is not readable inside its output root: %w", name, assetPath, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, "", fmt.Errorf("generator %q asset stat: %w", name, err)
	}
	after, err := root.Lstat(assetPath)
	if err != nil {
		return nil, "", fmt.Errorf("generator %q asset %q vanished from its output root before custody completed: %w", name, assetPath, err)
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, after) || !os.SameFile(after, info) {
		return nil, "", fmt.Errorf("generator %q asset %q did not remain a stable regular file inside its output root", name, assetPath)
	}
	nlink, ok := fileLinkCount(info)
	if !ok {
		return nil, "", fmt.Errorf("generator %q asset %q cannot be verified as exclusively named inside its output root: link count unavailable", name, assetPath)
	}
	if nlink != 1 {
		return nil, "", fmt.Errorf("generator %q asset %q is a hard link (its inode carries %d names): an asset must be exclusively named inside its output root", name, assetPath, nlink)
	}
	if info.Size() == 0 {
		return nil, "", fmt.Errorf("generator %q produced an empty asset", name)
	}
	if info.Size() > MaxGeneratedAssetBytes {
		return nil, "", fmt.Errorf("generator %q asset is %d bytes, which exceeds the %d byte bound", name, info.Size(), MaxGeneratedAssetBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxGeneratedAssetBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("generator %q asset read: %w", name, err)
	}
	final, err := root.Lstat(assetPath)
	if err != nil {
		return nil, "", fmt.Errorf("generator %q asset %q disappeared while it was being read: %w", name, assetPath, err)
	}
	if !os.SameFile(info, final) {
		return nil, "", fmt.Errorf("generator %q asset %q changed while it was being read", name, assetPath)
	}
	if int64(len(data)) > MaxGeneratedAssetBytes {
		return nil, "", fmt.Errorf("generator %q asset exceeds the %d byte bound", name, MaxGeneratedAssetBytes)
	}
	return data, strings.TrimSpace(answer.MIMEType), nil
}

func fileLinkCount(info os.FileInfo) (uint64, bool) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink), true
	}
	return 0, false
}

type ExecMediaGeneratorRunner struct{}

func (ExecMediaGeneratorRunner) Run(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
	cmd := exec.Command(cfg.Argv[0], cfg.Argv[1:]...)
	cmd.Stdin = strings.NewReader(string(stdin))
	var stdoutBuf, stderrBuf strings.Builder
	cmd.Stdout = &boundedWriter{w: &stdoutBuf, max: maxGeneratorStdout}
	cmd.Stderr = &boundedWriter{w: &stderrBuf, max: maxGeneratorStdout}
	timer := time.AfterFunc(time.Duration(cfg.TimeoutS)*time.Second, func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	})
	defer timer.Stop()
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderrBuf.String()))
	}
	return []byte(stdoutBuf.String()), nil
}

type boundedWriter struct {
	w   *strings.Builder
	max int
}

func (b *boundedWriter) Write(p []byte) (int, error) {
	if remaining := b.max - b.w.Len(); remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		b.w.Write(p)
	}
	return len(p), nil
}

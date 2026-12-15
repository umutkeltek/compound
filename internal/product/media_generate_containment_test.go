package product

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type pathRunner struct {
	path     string
	rootSeen string
}

func (r *pathRunner) Run(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
	var req map[string]any
	_ = json.Unmarshal(stdin, &req)
	if root, ok := req["output_dir"].(string); ok {
		r.rootSeen = root
	}
	return []byte(`{"path":` + strconv.Quote(r.path) + `,"mime_type":"image/png"}`), nil
}

func TestGeneratorCannotIngestFileOutsideOutputRoot(t *testing.T) {
	homePath := t.TempDir()
	enrollGenerator(t, homePath, "local-sdxl", imageGeneratorConfig())

	outside := filepath.Join(t.TempDir(), "not-an-asset.txt")
	if err := os.WriteFile(outside, []byte("SYNTHETIC-NOT-A-REAL-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &pathRunner{path: outside}
	_, err := GenerateContentDraftMedia(homePath, MediaGenerateRequest{
		Adapter: "local-sdxl",
		Prompt:  "give me a host file",
	}, runner, mediaGenNow)
	if err == nil {
		t.Fatal("a generator must not be able to ingest a file outside the output root Compound gave it")
	}
	if !strings.Contains(err.Error(), "output") {
		t.Fatalf("refusal must explain the containment boundary, got: %v", err)
	}
	if runner.rootSeen == "" {
		t.Fatal("the generator must be TOLD its output root; a boundary it cannot see is one it cannot honour")
	}
}

func TestGeneratorOutputRootIsPrivateAndCleanedUp(t *testing.T) {
	homePath := t.TempDir()
	enrollGenerator(t, homePath, "local-sdxl", imageGeneratorConfig())

	var rootDuringRun string
	var modeDuringRun os.FileMode
	runner := runnerFunc(func(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(stdin, &req); err != nil {
			return nil, err
		}
		root, _ := req["output_dir"].(string)
		rootDuringRun = root
		info, err := os.Stat(root)
		if err != nil {
			return nil, err
		}
		modeDuringRun = info.Mode().Perm()
		if err := os.WriteFile(filepath.Join(root, "out.png"), []byte("\x89PNG\r\n\x1a\nok"), 0o644); err != nil {
			return nil, err
		}
		return []byte(`{"path":"out.png","mime_type":"image/png"}`), nil
	})

	media, err := GenerateContentDraftMedia(homePath, MediaGenerateRequest{Adapter: "local-sdxl", Prompt: "p"}, runner, mediaGenNow)
	if err != nil {
		t.Fatalf("a generator writing inside its output root must succeed: %v", err)
	}
	if len(media.Bytes) == 0 {
		t.Fatal("asset bytes not returned")
	}
	if modeDuringRun&0o077 != 0 {
		t.Fatalf("output root mode = %v, want owner-only: another local user must not read a render in progress", modeDuringRun)
	}
	if _, err := os.Stat(rootDuringRun); !os.IsNotExist(err) {
		t.Fatalf("output root %q survived the run; a per-run root must not accumulate", rootDuringRun)
	}
}

func TestGeneratorCannotEscapeOutputRootBySymlink(t *testing.T) {
	homePath := t.TempDir()
	enrollGenerator(t, homePath, "local-sdxl", imageGeneratorConfig())

	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("SYNTHETIC-NOT-A-REAL-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := runnerFunc(func(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(stdin, &req); err != nil {
			return nil, err
		}
		root, _ := req["output_dir"].(string)
		if err := os.Symlink(outside, filepath.Join(root, "out.png")); err != nil {
			return nil, err
		}
		return []byte(`{"path":"out.png","mime_type":"image/png"}`), nil
	})

	if _, err := GenerateContentDraftMedia(homePath, MediaGenerateRequest{Adapter: "local-sdxl", Prompt: "p"}, runner, mediaGenNow); err == nil {
		t.Fatal("a symlink inside the output root pointing outside it must be refused")
	}
}

func TestGeneratedMediaCarriesItsParameters(t *testing.T) {
	homePath := t.TempDir()
	enrollGenerator(t, homePath, "local-sdxl", imageGeneratorConfig())
	runner := runnerFunc(func(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(stdin, &req); err != nil {
			return nil, err
		}
		root, _ := req["output_dir"].(string)
		if err := os.WriteFile(filepath.Join(root, "out.png"), []byte("\x89PNG\r\n\x1a\nok"), 0o644); err != nil {
			return nil, err
		}
		return []byte(`{"path":"out.png"}`), nil
	})

	media, err := GenerateContentDraftMedia(homePath, MediaGenerateRequest{
		Adapter: "local-sdxl",
		Prompt:  "p",
		Params:  map[string]string{"seed": "42", "steps": "30"},
	}, runner, mediaGenNow)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if media.Params["seed"] != "42" || media.Params["steps"] != "30" {
		t.Fatalf("generation params not persisted, so the asset cannot be reproduced from its record: %+v", media.Params)
	}

	draft, err := RecordContentDraft(homePath, ContentDraftInput{
		ProductID: "product:prod_synth_a",
		Platform:  "instagram",
		Body:      "b",
		ExpiresAt: mediaGenNow.Add(time.Hour),
		Media:     []ContentDraftMediaInput{media},
	}, mediaGenNow)
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if draft.Media[0].Params["seed"] != "42" {
		t.Fatalf("params lost on attach: %+v", draft.Media[0])
	}
}

func TestGeneratorCannotEscapeOutputRootByIntermediateSymlink(t *testing.T) {
	homePath := t.TempDir()
	enrollGenerator(t, homePath, "local-sdxl", imageGeneratorConfig())

	outsideDir := t.TempDir()
	secret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secret, []byte("SYNTHETIC-NOT-A-REAL-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := runnerFunc(func(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(stdin, &req); err != nil {
			return nil, err
		}
		root, _ := req["output_dir"].(string)
		if err := os.Symlink(outsideDir, filepath.Join(root, "escape")); err != nil {
			return nil, err
		}
		return []byte(`{"path":"escape/secret.txt","mime_type":"image/png"}`), nil
	})

	media, err := GenerateContentDraftMedia(homePath, MediaGenerateRequest{
		Adapter: "local-sdxl",
		Prompt:  "p",
	}, runner, mediaGenNow)
	if err == nil {
		t.Fatalf("custody must refuse an asset reached through an intermediate symlink out of the output root; instead it ingested %q", media.Bytes)
	}
}

func TestGeneratorCannotIngestHardlinkedOutsideFile(t *testing.T) {
	homePath := t.TempDir()
	enrollGenerator(t, homePath, "local-sdxl", imageGeneratorConfig())

	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("SYNTHETIC-NOT-A-REAL-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := runnerFunc(func(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(stdin, &req); err != nil {
			return nil, err
		}
		root, _ := req["output_dir"].(string)
		if err := os.Link(outside, filepath.Join(root, "out.png")); err != nil {
			return nil, err
		}
		return []byte(`{"path":"out.png","mime_type":"image/png"}`), nil
	})

	if _, err := GenerateContentDraftMedia(homePath, MediaGenerateRequest{
		Adapter: "local-sdxl",
		Prompt:  "p",
	}, runner, mediaGenNow); err == nil {
		t.Fatal("a hard link to a file outside the output root must not be custodied: the same inode has a name Compound does not control")
	}
}

func TestGeneratorCustodySurvivesOutputRootSwap(t *testing.T) {
	homePath := t.TempDir()
	enrollGenerator(t, homePath, "local-sdxl", imageGeneratorConfig())

	const original = "\x89PNG\r\n\x1a\nORIGINAL-RENDER"
	var moved string
	t.Cleanup(func() {
		if moved != "" {
			_ = os.RemoveAll(moved)
		}
	})

	runner := runnerFunc(func(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(stdin, &req); err != nil {
			return nil, err
		}
		root, _ := req["output_dir"].(string)
		if err := os.WriteFile(filepath.Join(root, "out.png"), []byte(original), 0o644); err != nil {
			return nil, err
		}
		moved = root + "-swapped-out"
		if err := os.Rename(root, moved); err != nil {
			return nil, err
		}
		if err := os.Mkdir(root, 0o700); err != nil {
			return nil, err
		}
		decoy := filepath.Join(root, "out.png")
		if err := os.WriteFile(decoy, []byte("DECOY-RENDER"), 0o644); err != nil {
			return nil, err
		}
		return []byte(`{"path":"out.png","mime_type":"image/png"}`), nil
	})

	media, err := GenerateContentDraftMedia(homePath, MediaGenerateRequest{
		Adapter: "local-sdxl",
		Prompt:  "p",
	}, runner, mediaGenNow)
	if err != nil {
		t.Fatalf("a legitimate asset whose root path was swapped after the render must still be custodied through the original root descriptor: %v", err)
	}
	if string(media.Bytes) != original {
		t.Fatalf("custody read the swapped decoy %q instead of the rendered asset: root identity was not retained", media.Bytes)
	}
}

func TestGeneratorAbsolutePathAnswerIsRefused(t *testing.T) {
	homePath := t.TempDir()
	enrollGenerator(t, homePath, "local-sdxl", imageGeneratorConfig())

	runner := runnerFunc(func(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(stdin, &req); err != nil {
			return nil, err
		}
		root, _ := req["output_dir"].(string)
		if err := os.WriteFile(filepath.Join(root, "out.png"), []byte("\x89PNG\r\n\x1a\nlegit"), 0o644); err != nil {
			return nil, err
		}
		return []byte(`{"path":` + strconv.Quote(filepath.Join(root, "out.png")) + `,"mime_type":"image/png"}`), nil
	})

	_, err := GenerateContentDraftMedia(homePath, MediaGenerateRequest{Adapter: "local-sdxl", Prompt: "p"}, runner, mediaGenNow)
	if err == nil {
		t.Fatal("an absolute asset path must be refused outright, even when the file is real and inside the root")
	}
	if !strings.Contains(err.Error(), "relative") {
		t.Fatalf("refusal must name the relative-path contract, got: %v", err)
	}
}

func TestGeneratorNestedSubdirectoryAssetWorks(t *testing.T) {
	homePath := t.TempDir()
	enrollGenerator(t, homePath, "local-sdxl", imageGeneratorConfig())

	const bytes = "\x89PNG\r\n\x1a\nnested-but-legitimate"
	runner := runnerFunc(func(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) {
		var req map[string]any
		if err := json.Unmarshal(stdin, &req); err != nil {
			return nil, err
		}
		root, _ := req["output_dir"].(string)
		dir := filepath.Join(root, "renders", "v3")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "out.png"), []byte(bytes), 0o644); err != nil {
			return nil, err
		}
		return []byte(`{"path":"renders/v3/out.png","mime_type":"image/png"}`), nil
	})

	media, err := GenerateContentDraftMedia(homePath, MediaGenerateRequest{Adapter: "local-sdxl", Prompt: "p"}, runner, mediaGenNow)
	if err != nil {
		t.Fatalf("a nested asset inside the output root must be accepted: %v", err)
	}
	if string(media.Bytes) != bytes {
		t.Fatalf("nested asset bytes = %q, want %q", media.Bytes, bytes)
	}
}

type runnerFunc func(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error)

func (f runnerFunc) Run(cfg MediaGeneratorConfig, stdin []byte) ([]byte, error) { return f(cfg, stdin) }

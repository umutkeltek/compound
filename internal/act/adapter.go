package act

import (
	"encoding/json"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"compound/internal/envelope"
)

type Adapter interface {
	ReadCurrent(target envelope.ActionTarget) ([]byte, error)
	write(target envelope.ActionTarget, newValue []byte) error
}

type preImageRestorer interface {
	restorePreImage(target envelope.ActionTarget, preImage []byte) error
}

func restoreAdapterPreImage(adapter Adapter, target envelope.ActionTarget, preImage []byte) error {
	if restorer, ok := adapter.(preImageRestorer); ok {
		return restorer.restorePreImage(target, preImage)
	}
	return adapter.write(target, preImage)
}

type ConfigKeyAdapter struct{}

var _ Adapter = ConfigKeyAdapter{}

func NewConfigKeyAdapter() Adapter { return ConfigKeyAdapter{} }

func (ConfigKeyAdapter) ReadCurrent(target envelope.ActionTarget) ([]byte, error) {
	mutation, err := openConfigKeyMutation(target)
	if err != nil {
		return nil, err
	}
	defer mutation.close()
	return mutation.ReadCurrent(target)
}

func (ConfigKeyAdapter) write(target envelope.ActionTarget, newValue []byte) error {
	mutation, err := openConfigKeyMutation(target)
	if err != nil {
		return err
	}
	defer mutation.close()
	if _, err := mutation.ReadCurrent(target); err != nil {
		return err
	}
	if err := mutation.write(target, newValue); err != nil {
		return err
	}
	return mutation.commit()
}

func navigate(root map[string]any, dotted string) (any, error) {
	parts := splitKey(dotted)
	if len(parts) == 0 {
		return nil, fmt.Errorf("config-key: empty key")
	}
	var cur any = root
	for i, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("config-key %q: %q is not a mapping", dotted, strings.Join(parts[:i], "."))
		}
		v, ok := m[p]
		if !ok {
			return nil, fmt.Errorf("config-key %q: key %q not found", dotted, p)
		}
		cur = v
	}
	return cur, nil
}

func setLeaf(root map[string]any, dotted string, val any) error {
	parts := splitKey(dotted)
	if len(parts) == 0 {
		return fmt.Errorf("config-key: empty key")
	}
	cur := root
	for i := 0; i < len(parts)-1; i++ {
		next, ok := cur[parts[i]].(map[string]any)
		if !ok {
			return fmt.Errorf("config-key %q: %q is not a mapping", dotted, strings.Join(parts[:i+1], "."))
		}
		cur = next
	}
	leaf := parts[len(parts)-1]
	if _, ok := cur[leaf]; !ok {
		return fmt.Errorf("config-key %q: key %q not found", dotted, leaf)
	}
	cur[leaf] = val
	return nil
}

func splitKey(dotted string) []string {
	dotted = strings.TrimSpace(dotted)
	if dotted == "" {
		return nil
	}
	return strings.Split(dotted, ".")
}

func marshalScalar(v any) ([]byte, error) {
	out, err := yaml.Marshal(v)
	if err != nil {
		return nil, err
	}
	return []byte(strings.TrimRight(string(out), "\n")), nil
}

type FileArtifactAdapter struct{}

var _ Adapter = FileArtifactAdapter{}

func NewFileArtifactAdapter() Adapter { return FileArtifactAdapter{} }

const filePreImageSchema = "compound.file_preimage.v0.1"

type filePreImage struct {
	Schema  string `json:"schema"`
	Exists  bool   `json:"exists"`
	Content []byte `json:"content,omitempty"`
}

func encodeFilePreImage(exists bool, content []byte) []byte {
	b, _ := json.Marshal(filePreImage{Schema: filePreImageSchema, Exists: exists, Content: content})
	return b
}

func decodeFilePreImage(b []byte) (exists bool, content []byte) {
	var p filePreImage
	if err := json.Unmarshal(b, &p); err == nil && p.Schema == filePreImageSchema {
		return p.Exists, p.Content
	}
	return true, b
}

func (FileArtifactAdapter) ReadCurrent(target envelope.ActionTarget) ([]byte, error) {
	mutation := &fileArtifactMutation{}
	defer mutation.close()
	return mutation.ReadCurrent(target)
}

func (FileArtifactAdapter) write(target envelope.ActionTarget, value []byte) error {
	return applyFileArtifactMutation(target, value, false)
}

func (FileArtifactAdapter) restorePreImage(target envelope.ActionTarget, image []byte) error {
	return applyFileArtifactMutation(target, image, true)
}

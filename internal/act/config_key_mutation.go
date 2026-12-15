package act

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"compound/internal/envelope"
	"compound/internal/home"

	"gopkg.in/yaml.v3"
)

type configKeyMutation struct {
	root         *os.Root
	dir          string
	name         string
	parent       os.FileInfo
	before       []byte
	beforeInfo   os.FileInfo
	after        []byte
	afterInfo    os.FileInfo
	publication  *home.RootedFileCAS
	recoveryName string
}

func openConfigKeyMutation(target envelope.ActionTarget) (*configKeyMutation, error) {
	if strings.TrimSpace(target.Path) == "" {
		return nil, errors.New("config-key adapter requires target.path")
	}
	path, err := filepath.Abs(target.Path)
	if err != nil {
		return nil, err
	}
	dir, name := filepath.Dir(path), filepath.Base(path)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	parent, err := root.Stat(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	return &configKeyMutation{root: root, dir: dir, name: name, parent: parent}, nil
}

func (m *configKeyMutation) close() { _ = m.root.Close() }

func (m *configKeyMutation) verifyParent() error {
	info, err := os.Stat(m.dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || !os.SameFile(m.parent, info) {
		return errors.New("config-key target directory changed")
	}
	return nil
}

func (m *configKeyMutation) snapshot() ([]byte, os.FileInfo, error) {
	if err := m.verifyParent(); err != nil {
		return nil, nil, err
	}
	file, err := m.root.OpenFile(m.name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, errors.New("config-key target must be a regular file")
	}
	body, err := io.ReadAll(file)
	if err != nil {
		return nil, nil, err
	}
	after, err := m.root.Lstat(m.name)
	if err != nil {
		return nil, nil, err
	}
	if !sameConfigFile(before, after) || int64(len(body)) != after.Size() {
		return nil, nil, errors.New("config-key target changed during read")
	}
	return body, after, m.verifyParent()
}

func sameConfigFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func configMapping(body []byte) (map[string]any, error) {
	var root map[string]any
	if err := decodeConfigYAML(body, &root); err != nil {
		return nil, fmt.Errorf("parse config mapping: %w", err)
	}
	return root, nil
}

func decodeConfigYAML(body []byte, target any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.Join(errors.New("config-key write requires one document"), err)
	}
	return nil
}

func configScalar(value any) error {
	switch value.(type) {
	case map[string]any, map[any]any, []any:
		return errors.New("config-key values must be scalars")
	}
	return nil
}

func (m *configKeyMutation) ReadCurrent(target envelope.ActionTarget) ([]byte, error) {
	body, info, err := m.snapshot()
	if err != nil {
		return nil, err
	}
	if m.beforeInfo == nil {
		m.before, m.beforeInfo = body, info
	} else if m.afterInfo != nil {
		if err := m.checkPostimage(body, info); err != nil {
			return nil, err
		}
	}
	root, err := configMapping(body)
	if err != nil {
		return nil, err
	}
	value, err := navigate(root, target.ID)
	if err != nil {
		return nil, err
	}
	if err := configScalar(value); err != nil {
		return nil, err
	}
	return marshalScalar(value)
}

func (m *configKeyMutation) write(target envelope.ActionTarget, newValue []byte) error {
	root, err := configMapping(m.before)
	if err != nil {
		return err
	}
	var value any
	if err := decodeConfigYAML(newValue, &value); err != nil {
		return fmt.Errorf("parse config-key value: %w", err)
	}
	if err := configScalar(value); err != nil {
		return err
	}
	if err := setLeaf(root, target.ID, value); err != nil {
		return err
	}
	var body []byte
	if strings.EqualFold(filepath.Ext(m.name), ".json") {
		body, err = json.MarshalIndent(root, "", "  ")
		body = append(body, '\n')
	} else {
		body, err = yaml.Marshal(root)
	}
	if err != nil {
		return err
	}
	return m.publish(body)
}

func (m *configKeyMutation) publish(body []byte) error {
	return m.publishMode(body, m.beforeInfo.Mode().Perm())
}

func (m *configKeyMutation) publishMode(body []byte, mode os.FileMode) error {
	if err := home.GuardProfileWrite(filepath.Join(m.dir, m.name)); err != nil {
		return err
	}
	current, info, err := m.snapshot()
	if m.beforeInfo == nil {
		if !errors.Is(err, os.ErrNotExist) {
			return errors.Join(errors.New("file target no longer absent before publication"), err)
		}
	} else {
		if err != nil {
			return err
		}
		if !sameConfigFile(m.beforeInfo, info) || !bytes.Equal(m.before, current) {
			return errors.New("file preimage changed before publication")
		}
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	m.recoveryName = ".compound-config-" + hex.EncodeToString(nonce[:])
	file, err := m.root.OpenFile(m.recoveryName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if m.publication == nil || m.publication.State() == home.RootedFileCASNotPublished {
			_ = m.root.Remove(m.recoveryName)
		}
	}()
	if _, err := file.Write(body); err != nil {
		file.Close()
		return err
	}
	if err := file.Chmod(mode); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	m.afterInfo, err = file.Stat()
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	if err := m.verifyParent(); err != nil {
		return err
	}
	m.after = body
	m.publication, err = home.BeginRootedFileCAS(m.root, m.name, m.recoveryName, m.before, m.beforeInfo, body, m.afterInfo)
	if m.publication != nil && m.publication.State() != home.RootedFileCASNotPublished && err != nil {
		return configMutationUncertain{fmt.Errorf("config-key publication unresolved, recovery file %s: %w", filepath.Join(m.dir, m.recoveryName), err)}
	}
	return err
}

func (m *configKeyMutation) checkPostimage(body []byte, info os.FileInfo) error {
	if !sameConfigFile(m.afterInfo, info) || !bytes.Equal(m.after, body) {
		return fmt.Errorf("config-key postimage changed; preserve recovery file %s", filepath.Join(m.dir, m.recoveryName))
	}
	return nil
}

func (m *configKeyMutation) verifyPostimage() error {
	body, info, err := m.snapshot()
	if err != nil {
		return err
	}
	return m.checkPostimage(body, info)
}

func (m *configKeyMutation) restorePreImage(target envelope.ActionTarget, preImage []byte) error {
	if m.publication == nil {
		return m.write(target, preImage)
	}
	if err := m.verifyPostimage(); err != nil {
		return err
	}
	return m.publication.Rollback()
}

func (m *configKeyMutation) commit() error {
	if err := m.verifyPostimage(); err != nil {
		return err
	}
	return m.publication.Commit()
}

type configMutationUncertain struct{ error }

func (configMutationUncertain) MutationMayHaveOccurred() bool { return true }

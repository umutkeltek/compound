package act

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"compound/internal/envelope"
	"compound/internal/home"
)

type localActMutation interface {
	Adapter
	close()
	commit() error
}

type fileArtifactMutation struct {
	target           envelope.ActionTarget
	targetFile       *configKeyMutation
	before           []byte
	beforeInfo       os.FileInfo
	captured         bool
	operationStarted bool
	removalStarted   bool
	removed          bool
}

func (m *fileArtifactMutation) close() {
	if m.targetFile != nil {
		m.targetFile.close()
	}
}

func (m *fileArtifactMutation) open(create bool) error {
	if m.targetFile != nil {
		return nil
	}
	if strings.TrimSpace(m.target.Path) == "" {
		return errors.New("file-artifact adapter requires target.path")
	}
	if create {
		if err := home.GuardProfileWrite(m.target.Path); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(m.target.Path), 0o755); err != nil {
			return err
		}
	}
	local, err := openConfigKeyMutation(m.target)
	if err != nil {
		return err
	}
	m.targetFile = local
	return nil
}

func (m *fileArtifactMutation) snapshot() ([]byte, os.FileInfo, error) {
	if err := m.open(false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	body, info, err := m.targetFile.snapshot()
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, m.targetFile.verifyParent()
	}
	return body, info, err
}

func (m *fileArtifactMutation) readSnapshot(target envelope.ActionTarget) ([]byte, error) {
	if target != m.target {
		return nil, errors.New("file-artifact target changed during mutation")
	}
	body, info, err := m.snapshot()
	if err != nil {
		return nil, err
	}
	return encodeFilePreImage(info != nil, body), nil
}

func (m *fileArtifactMutation) ReadCurrent(target envelope.ActionTarget) ([]byte, error) {
	if !m.captured {
		m.target = target
		body, info, err := m.snapshot()
		if err != nil {
			return nil, err
		}
		m.before, m.beforeInfo, m.captured = body, info, true
		return encodeFilePreImage(info != nil, body), nil
	}
	if target != m.target {
		return nil, errors.New("file-artifact target changed during mutation")
	}
	body, info, err := m.snapshot()
	if err != nil {
		return nil, err
	}
	if m.removalStarted && info != nil {
		return nil, errors.New("file artifact no longer absent after removal")
	}
	if m.targetFile != nil && m.targetFile.publication != nil {
		if info == nil {
			return nil, errors.New("published file artifact is missing")
		}
		if err := m.targetFile.checkPostimage(body, info); err != nil {
			return nil, err
		}
	}
	return encodeFilePreImage(info != nil, body), nil
}

func (m *fileArtifactMutation) write(target envelope.ActionTarget, value []byte) error {
	if target != m.target || !m.captured || m.operationStarted {
		return errors.New("file-artifact mutation has no exact captured preimage")
	}
	m.operationStarted = true
	return m.publish(value)
}

func (m *fileArtifactMutation) publish(body []byte) error {
	if err := m.open(true); err != nil {
		return err
	}
	m.targetFile.before, m.targetFile.beforeInfo = m.before, m.beforeInfo
	perm := os.FileMode(0o644)
	if m.beforeInfo != nil {
		perm = m.beforeInfo.Mode().Perm()
	}
	return m.targetFile.publishMode(body, perm)
}

func (m *fileArtifactMutation) restorePreImage(target envelope.ActionTarget, image []byte) error {
	if target != m.target || !m.captured {
		return errors.New("file-artifact restore has no exact captured preimage")
	}
	if m.operationStarted {
		return m.rollback()
	}
	m.operationStarted = true
	exists, content := decodeFilePreImage(image)
	if exists {
		return m.publish(content)
	}
	m.removalStarted = true
	if m.beforeInfo == nil {
		return m.requireAbsent()
	}
	if err := home.GuardProfileWrite(m.target.Path); err != nil {
		return err
	}
	if err := m.targetFile.verifyParent(); err != nil {
		return err
	}
	if err := home.RemoveRootedRegularFileIfCurrent(m.targetFile.root, m.targetFile.name, "file artifact", m.before, m.beforeInfo); err != nil {
		return configMutationUncertain{fmt.Errorf("remove exact file-artifact preimage: %w", err)}
	}
	m.removed = true
	return nil
}

func (m *fileArtifactMutation) requireAbsent() error {
	_, current, err := m.snapshot()
	if err != nil {
		return err
	}
	if current != nil {
		return errors.New("file artifact no longer absent after removal")
	}
	return nil
}

func (m *fileArtifactMutation) commit() error {
	if m.removalStarted {
		return m.requireAbsent()
	}
	return m.targetFile.commit()
}

func (m *fileArtifactMutation) rollback() error {
	if !m.removalStarted {
		if m.targetFile == nil || m.targetFile.publication == nil {
			return errors.New("file-artifact publication has no exact rollback state")
		}
		if err := m.targetFile.verifyPostimage(); err != nil {
			return err
		}
		return m.targetFile.publication.Rollback()
	}
	if err := m.requireAbsent(); err != nil {
		return err
	}
	if m.beforeInfo == nil {
		return nil
	}
	if !m.removed {
		return errors.New("file-artifact removal outcome requires recovery")
	}
	m.targetFile.before, m.targetFile.beforeInfo = nil, nil
	if err := m.targetFile.publishMode(m.before, m.beforeInfo.Mode().Perm()); err != nil {
		return err
	}
	return m.targetFile.commit()
}

func applyFileArtifactMutation(target envelope.ActionTarget, value []byte, restore bool) error {
	mutation := &fileArtifactMutation{}
	defer mutation.close()
	if _, err := mutation.ReadCurrent(target); err != nil {
		return err
	}
	var err error
	if restore {
		err = mutation.restorePreImage(target, value)
	} else {
		err = mutation.write(target, value)
	}
	if err != nil {
		return err
	}
	return mutation.commit()
}

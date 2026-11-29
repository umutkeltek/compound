package act

import (
	"bytes"
	"errors"

	"compound/internal/envelope"
)

type actNoEffectError struct{ cause error }

func (e *actNoEffectError) Error() string { return e.cause.Error() }

func (e *actNoEffectError) Unwrap() error { return e.cause }

func ConfirmedNoEffect(err error) bool {
	var unresolved *RecoveryRequiredError
	if errors.As(err, &unresolved) {
		return false
	}
	var marked *actNoEffectError
	return errors.As(err, &marked)
}

func verifiedLocalRollback(adapter Adapter, target envelope.ActionTarget, expected []byte) bool {
	switch local := adapter.(type) {
	case *configKeyMutation:
		body, info, err := local.snapshot()
		return err == nil && sameConfigFile(local.beforeInfo, info) && bytes.Equal(local.before, body)
	case *fileArtifactMutation:
		actual, err := local.readSnapshot(target)
		return err == nil && bytes.Equal(expected, actual)
	}
	return false
}

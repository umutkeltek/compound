package operatornotice

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"time"
)

const devicePhoneCapability = "operator_notice.phone.device.answers"

const devicePhoneScopeSchema = "compound.device_phone_scope.v0.1"

var phoneDeviceID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

var adapterDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

type devicePhoneScope struct {
	SchemaVersion string `json:"schema_version"`
	DeviceID      string `json:"device_id"`
	AdapterDigest string `json:"adapter_sha256"`
	NotAfter      string `json:"not_after"`
}

type devicePhoneRoute struct {
	answerRoute string
	destination string
}

func loadDevicePhoneRoute(scopePath, adapterPath string, now time.Time) (devicePhoneRoute, error) {
	body, err := os.ReadFile(scopePath)
	if err != nil {
		return devicePhoneRoute{}, err
	}
	var scope devicePhoneScope
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&scope); err != nil {
		return devicePhoneRoute{}, fmt.Errorf("device scope: %w", err)
	}
	if scope.SchemaVersion != devicePhoneScopeSchema || !phoneDeviceID.MatchString(scope.DeviceID) || !adapterDigest.MatchString(scope.AdapterDigest) {
		return devicePhoneRoute{}, fmt.Errorf("a %s scope for one paired device and one adapter digest is required", devicePhoneScopeSchema)
	}
	end, err := time.Parse(time.RFC3339, scope.NotAfter)
	if err != nil {
		return devicePhoneRoute{}, fmt.Errorf("a device scope needs an RFC3339 not_after")
	}
	if !now.Before(end) {
		return devicePhoneRoute{}, fmt.Errorf("the approved device scope ended at %s", scope.NotAfter)
	}
	adapter, err := os.ReadFile(adapterPath)
	if err != nil {
		return devicePhoneRoute{}, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(adapter)) != scope.AdapterDigest {
		return devicePhoneRoute{}, fmt.Errorf("device adapter does not match the approved adapter")
	}
	return devicePhoneRoute{
		answerRoute: "device:" + scope.DeviceID,
		destination: fmt.Sprintf("device:%s:answers:%x", scope.DeviceID, sha256.Sum256(body)),
	}, nil
}

func phoneDeviceAnswer(homePath string, route devicePhoneRoute, id, answer, receipt, originalLine string, now time.Time) (PhoneView, error) {
	if (answer != "yes" && answer != "no") || !providerMessageID.MatchString(receipt) {
		return PhoneView{}, fmt.Errorf("an exact yes or no and a numeric device receipt are required")
	}
	return phoneFindUpdate(homePath, id, now, func(e ReturnQueueEntry) (bool, error) {
		q := e.Phone
		if originalLine != q.line(id) {
			return false, fmt.Errorf("answer does not match the question")
		}
		if q.Answer != "" {
			if q.Answer == answer && q.MessageID == receipt && q.Route == route.answerRoute {
				return false, nil
			}
			return false, fmt.Errorf("question is already answered")
		}
		if state := phoneView(e, now).Status; e.Status != ReturnQueueQueued || (state != "open" && state != "issued") {
			return false, fmt.Errorf("question is not open for an answer")
		}
		body := "record_device_answer\x00" + q.line(id) + "\x00" + answer + "\x00" + receipt
		grant := &phoneGrantRoute{
			capability: devicePhoneCapability, destination: route.destination,
			preview:  fmt.Sprintf("record_device_answer %s %s receipt %s from %s", id, answer, receipt, route.answerRoute),
			rollback: "the answer stays recorded; the asking agent reverses any step it took on it",
		}
		if err := authorizePhoneGrant(homePath, e, "record_device_answer", body, true, grant, now); err != nil {
			return false, err
		}
		q.Answer, q.Answered, q.MessageID, q.Route = answer, now.UTC().Format(time.RFC3339), receipt, route.answerRoute
		return true, nil
	})
}

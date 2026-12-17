package operatornotice

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const devicePhoneCapability = "operator_notice.phone.device.answers"

const devicePhoneScopeSchema = "compound.device_phone_scope.v0.2"

const deviceAnswerStatementSchema = "compound.device_answer.v1"

const deviceSignedAtSkew = 10 * time.Minute

var phoneDeviceID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

var deviceSignedAt = regexp.MustCompile(`^[1-9][0-9]{0,11}$`)

var strictBase64 = base64.StdEncoding.Strict()

type devicePhoneScope struct {
	SchemaVersion string `json:"schema_version"`
	DeviceID      string `json:"device_id"`
	PublicKey     string `json:"public_key_spki_b64"`
	NotAfter      string `json:"not_after"`
}

type devicePhoneRoute struct {
	deviceID    string
	destination string
	key         *ecdsa.PublicKey
	notAfter    time.Time
}

func (r devicePhoneRoute) answerRoute() string { return "device:" + r.deviceID }

func loadDevicePhoneRoute(scopePath string) (devicePhoneRoute, error) {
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
	if _, err := decoder.Token(); err != io.EOF {
		return devicePhoneRoute{}, fmt.Errorf("device scope: one JSON object is required")
	}
	if scope.SchemaVersion != devicePhoneScopeSchema || !phoneDeviceID.MatchString(scope.DeviceID) {
		return devicePhoneRoute{}, fmt.Errorf("a %s scope for one paired device is required", devicePhoneScopeSchema)
	}
	end, err := time.Parse(time.RFC3339, scope.NotAfter)
	if err != nil {
		return devicePhoneRoute{}, fmt.Errorf("a device scope needs an RFC3339 not_after")
	}
	der, err := strictBase64.DecodeString(scope.PublicKey)
	if err != nil {
		return devicePhoneRoute{}, fmt.Errorf("device scope public_key_spki_b64 is not standard base64")
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	key, ok := parsed.(*ecdsa.PublicKey)
	if err != nil || !ok || key.Curve != elliptic.P256() {
		return devicePhoneRoute{}, fmt.Errorf("device scope key must be an EC P-256 public key")
	}
	return devicePhoneRoute{
		deviceID:    scope.DeviceID,
		destination: fmt.Sprintf("device:%s:answers:%x", scope.DeviceID, sha256.Sum256(body)),
		key:         key,
		notAfter:    end,
	}, nil
}

func deviceQuestionDigest(q *PhoneQuestion) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(q.Question+"\n"+q.Yes+"\n"+q.No+"\n"+q.Deadline)))
}

func deviceAnswerStatement(deviceID, id string, q *PhoneQuestion, answer, signedAt string) string {
	return strings.Join([]string{deviceAnswerStatementSchema, deviceID, id, deviceQuestionDigest(q), answer, signedAt}, "\n")
}

func deviceAnswerBody(route devicePhoneRoute, id string, q *PhoneQuestion, answer, receipt, signedAt, signature string) string {
	return "record_device_answer\x00" + deviceAnswerStatement(route.deviceID, id, q, answer, signedAt) + "\x00" + receipt + "\x00" + signature
}

func (r devicePhoneRoute) verify(id string, q *PhoneQuestion, answer, signedAt, signature string) error {
	sig, err := strictBase64.DecodeString(signature)
	if err != nil || len(sig) == 0 || len(sig) > 72 {
		return fmt.Errorf("the device signature is not standard base64 of a DER ECDSA signature")
	}
	digest := sha256.Sum256([]byte(deviceAnswerStatement(r.deviceID, id, q, answer, signedAt)))
	if !ecdsa.VerifyASN1(r.key, digest[:], sig) {
		return fmt.Errorf("the device signature does not verify for this device, question and answer")
	}
	return nil
}

func deviceSignedTime(signedAt string) (time.Time, error) {
	if !deviceSignedAt.MatchString(signedAt) {
		return time.Time{}, fmt.Errorf("SIGNED_AT must be decimal unix seconds")
	}
	seconds, err := strconv.ParseInt(signedAt, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("SIGNED_AT must be decimal unix seconds")
	}
	return time.Unix(seconds, 0).UTC(), nil
}

func deviceSignedInWindow(e ReturnQueueEntry, signed, latest time.Time) bool {
	created, err := time.Parse(time.RFC3339, e.At)
	return err == nil && !signed.Before(created) && !signed.After(latest)
}

func phoneDeviceAnswer(homePath string, route devicePhoneRoute, id, answer, receipt, signedAt, signature string, clock phoneClock) (PhoneView, error) {
	if (answer != "yes" && answer != "no") || !providerMessageID.MatchString(receipt) {
		return PhoneView{}, fmt.Errorf("an exact yes or no and a numeric device receipt are required")
	}
	signed, err := deviceSignedTime(signedAt)
	if err != nil {
		return PhoneView{}, err
	}
	return phoneFindUpdate(homePath, id, clock, func(e ReturnQueueEntry, now time.Time) (bool, error) {
		q := e.Phone
		if !now.Before(route.notAfter) {
			return false, fmt.Errorf("the approved device scope ended at %s", route.notAfter.Format(time.RFC3339))
		}
		if err := route.verify(id, q, answer, signedAt, signature); err != nil {
			return false, err
		}
		if !deviceSignedInWindow(e, signed, now.Add(deviceSignedAtSkew)) {
			return false, fmt.Errorf("SIGNED_AT is before the question was created or more than %s after now", deviceSignedAtSkew)
		}
		if q.Answer != "" {
			if q.Answer == answer && q.MessageID == receipt && q.Route == route.answerRoute() && q.SignedAt == signedAt && q.Signature == signature {
				return false, nil
			}
			return false, fmt.Errorf("question is already answered")
		}
		if state := phoneView(e, now).Status; e.Status != ReturnQueueQueued || (state != "open" && state != "issued") {
			return false, fmt.Errorf("question is not open for an answer")
		}
		body := deviceAnswerBody(route, id, q, answer, receipt, signedAt, signature)
		grant := &phoneGrantRoute{
			capability: devicePhoneCapability, destination: route.destination,
			preview:  fmt.Sprintf("record_device_answer %s %s receipt %s signed by %s", id, answer, receipt, route.answerRoute()),
			rollback: "the answer stays recorded; the asking agent reverses any step it took on it",
		}
		if err := authorizePhoneGrant(homePath, e, "record_device_answer", body, true, grant, now); err != nil {
			return false, err
		}
		q.Answer, q.Answered, q.MessageID, q.Route = answer, now.UTC().Format(time.RFC3339), receipt, route.answerRoute()
		q.SignedAt, q.Signature = signedAt, signature
		return true, nil
	})
}

type deviceAnswerCheck struct {
	ID          string `json:"id"`
	Result      string `json:"result"`
	AnswerRoute string `json:"answer_route"`
	Answer      string `json:"answer,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

func deviceAnswerProblem(route devicePhoneRoute, e ReturnQueueEntry) string {
	q := e.Phone
	if q.Answer == "" || q.Route != route.answerRoute() || q.Signature == "" {
		return "no signed answer from this device is recorded"
	}
	if err := route.verify(e.ID, q, q.Answer, q.SignedAt, q.Signature); err != nil {
		return err.Error()
	}
	signed, signedErr := deviceSignedTime(q.SignedAt)
	answered, answeredErr := time.Parse(time.RFC3339, q.Answered)
	deadline, deadlineErr := time.Parse(time.RFC3339, q.Deadline)
	if signedErr != nil || answeredErr != nil || deadlineErr != nil || !deviceSignedInWindow(e, signed, answered.Add(deviceSignedAtSkew)) ||
		!answered.Before(route.notAfter) || !answered.Before(deadline) {
		return "the recorded times are outside the question's or the scope's window"
	}
	return ""
}

func runDeviceVerify(homePath, scopePath, id string, stdout, stderr io.Writer) int {
	route, err := loadDevicePhoneRoute(scopePath)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	entries, err := readReturnQueue(homePath)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	for _, e := range entries {
		if e.ID != id || e.Phone == nil {
			continue
		}
		check := deviceAnswerCheck{ID: id, Result: "valid", AnswerRoute: route.answerRoute(), Answer: e.Phone.Answer}
		if check.Reason = deviceAnswerProblem(route, e); check.Reason != "" {
			check.Result = "invalid"
			writeJSON(stdout, stderr, check)
			return 1
		}
		return writeJSON(stdout, stderr, check)
	}
	fmt.Fprintf(stderr, "no phone question %s\n", id)
	return 1
}

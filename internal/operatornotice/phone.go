package operatornotice

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"compound/internal/envelope"
	"compound/internal/work"
)

const phoneRoute = "operator-direct"

var phoneItemID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,160}$`)
var providerMessageID = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)

// PhoneQuestion is an explicit opt-in on one existing return-queue entry.
// A response records a choice for the asking agent. It never executes a command
// or stands in for an approval required by policy.
type PhoneQuestion struct {
	ItemID    string `json:"item_id"`
	Question  string `json:"question"`
	Yes       string `json:"yes"`
	No        string `json:"no"`
	Deadline  string `json:"deadline"`
	Phone     bool   `json:"deliver_to_phone"`
	Reason    string `json:"reason,omitempty"`
	Actor     string `json:"actor,omitempty"`
	IssuedAt  string `json:"issued_at,omitempty"`
	Answer    string `json:"answer,omitempty"`
	Answered  string `json:"answered_at,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	Route     string `json:"answer_route,omitempty"`
	Signature string `json:"answer_signature,omitempty"`
	SignedAt  string `json:"answer_signed_at,omitempty"`
	Withdrawn string `json:"withdrawn_at,omitempty"`
}

var phoneLineLabels = []string{" Yes: ", " No: ", " No reply by "}

type phoneClock func() time.Time

func fixedPhoneClock(now time.Time) phoneClock {
	return func() time.Time { return now }
}

var PhoneReasons = map[string]string{
	"money":       "money past an approved budget",
	"cannot-undo": "a step that cannot be undone",
	"his-name":    "the operator's name or signature",
	"his-hands":   "the operator's hands: a code, a device or a login only the operator has",
}

const phoneReasonRefusal = `a question to the operator needs "reason": one of
  money        money past an approved budget
  cannot-undo  a step that cannot be undone
  his-name     the operator's name or signature
  his-hands    a code, a device or a login only the operator has
Anything else an agent decides, without asking:
  - take the default you would have named;
  - for a pick between two versions, take a blind pick by a second model family;
  - write the reason and the undo in the row;
  - the operator reads it in the daily report.`

func (q PhoneQuestion) line(id string) string {
	deadline, _ := time.Parse(time.RFC3339, q.Deadline)
	return fmt.Sprintf("%s: %s Yes: %s No: %s No reply by %s UTC: %s Reply to this message with yes or no.",
		id, q.Question, q.Yes, q.No, deadline.UTC().Format("02 Jan 2006 15:04"), q.No)
}

func (q PhoneQuestion) validate(now time.Time) error {
	deadline, err := time.Parse(time.RFC3339, q.Deadline)
	if !phoneItemID.MatchString(q.ItemID) || err != nil || !now.Before(deadline) {
		return fmt.Errorf("a valid item id and future RFC3339 deadline are required")
	}
	for _, field := range []string{q.Question, q.Yes, q.No} {
		if field == "" || strings.TrimSpace(field) != field || strings.ContainsFunc(field, unicode.IsControl) ||
			strings.ContainsAny(field, "\u2028\u2029") {
			return fmt.Errorf("question, yes and no must be nonempty, single-line text")
		}
		for _, label := range phoneLineLabels {
			if strings.Contains(" "+field+" ", label) {
				return fmt.Errorf("question, yes and no must not contain the line labels \"Yes:\", \"No:\" or \"No reply by\"")
			}
		}
	}
	if !strings.HasSuffix(q.Question, "?") || strings.Count(q.Question, "?") != 1 ||
		strings.ContainsAny(q.Yes+q.No, "?") || utf8.RuneCountInString(q.line(ReturnQueueIDFor(q.ItemID, "phone"))) > 420 {
		return fmt.Errorf("one yes/no question and a complete phone line of at most 420 characters are required")
	}
	if q.Actor != "" || q.IssuedAt != "" || q.Answer != "" || q.Answered != "" || q.MessageID != "" || q.Route != "" ||
		q.Signature != "" || q.SignedAt != "" || q.Withdrawn != "" {
		return fmt.Errorf("phone lifecycle fields are assigned by the queue")
	}
	return nil
}

type PhoneView struct {
	ID        string `json:"id"`
	ItemID    string `json:"item_id"`
	Line      string `json:"line"`
	Status    string `json:"status"`
	Answer    string `json:"answer,omitempty"`
	Route     string `json:"answer_route,omitempty"`
	Question  string `json:"question"`
	Yes       string `json:"yes"`
	No        string `json:"no"`
	Deadline  string `json:"deadline"`
	CreatedAt string `json:"created_at"`
}

func phoneView(e ReturnQueueEntry, now time.Time) PhoneView {
	q := e.Phone
	v := PhoneView{ID: e.ID, ItemID: q.ItemID, Line: q.line(e.ID), Status: "open", Answer: q.Answer, Route: q.Route,
		Question: q.Question, Yes: q.Yes, No: q.No, Deadline: q.Deadline, CreatedAt: e.At}
	deadline, err := time.Parse(time.RFC3339, q.Deadline)
	switch {
	case q.Withdrawn != "":
		v.Status = "withdrawn"
	case q.Answer != "":
		v.Status = "answered"
	case err != nil:
		v.Status = "invalid"
	case !now.Before(deadline):
		v.Status, v.Answer = "defaulted", "no"
	case q.IssuedAt != "":
		v.Status = "issued"
	}
	return v
}

func ReadPhoneQuestions(homePath string, now time.Time) ([]PhoneView, error) {
	entries, err := readReturnQueue(homePath)
	if err != nil {
		return nil, err
	}
	closed := phoneJobClosed(homePath)
	var views []PhoneView
	for _, e := range entries {
		if e.Phone == nil {
			continue
		}
		v := phoneView(e, now)
		if (v.Status == "open" || v.Status == "issued") && closed(e.WorkID) {
			v.Status = "job_closed"
		}
		views = append(views, v)
	}
	return views, nil
}

func phoneJobClosed(homePath string) func(string) bool {
	store, err := work.OpenReadOnly(homePath)
	seen := map[string]bool{}
	return func(workID string) bool {
		if err != nil || workID == "" {
			return false
		}
		if v, ok := seen[workID]; ok {
			return v
		}
		w, getErr := store.Get(workID)
		v := getErr == nil && w.State != "claimed" && w.State != "running" && w.State != "verifying"
		seen[workID] = v
		return v
	}
}

func phoneStage(homePath, workID, actor string, q PhoneQuestion, now time.Time) (PhoneView, error) {
	return phoneStageWith(homePath, workID, actor, q, fixedPhoneClock(now))
}

func phoneStageWith(homePath, workID, actor string, q PhoneQuestion, clock phoneClock) (PhoneView, error) {
	if _, ok := PhoneReasons[q.Reason]; !ok {
		return PhoneView{}, fmt.Errorf("%s", phoneReasonRefusal)
	}
	id := ReturnQueueIDFor(q.ItemID, "phone")
	return phoneUpdate(homePath, clock, func(entries []ReturnQueueEntry, now time.Time) ([]ReturnQueueEntry, ReturnQueueEntry, error) {
		if err := q.validate(now); err != nil {
			return entries, ReturnQueueEntry{}, err
		}
		q.Actor = actor
		// The queue's normal key separates the phone choice from its existing
		// deferred notification. Both use the same store and lock.
		e := ReturnQueueEntry{
			ID: id, At: now.UTC().Format(time.RFC3339), Kind: "phone", WorkID: workID,
			Summary: q.Question, Status: ReturnQueueQueued, Phone: &q,
		}
		for _, prior := range entries {
			if prior.ID == id {
				return entries, ReturnQueueEntry{}, fmt.Errorf("phone question %s already exists", id)
			}
		}
		if err := authorizePhone(homePath, e, "stage_phone_question", false, now); err != nil {
			return entries, ReturnQueueEntry{}, err
		}
		return append(entries, e), e, nil
	})
}

func phoneTake(homePath string, now time.Time) (PhoneView, error) {
	return phoneTakeWith(homePath, nil, fixedPhoneClock(now))
}

func phoneTakeForRoute(homePath string, route *telegramPhoneRoute, now time.Time) (PhoneView, error) {
	return phoneTakeWith(homePath, route, fixedPhoneClock(now))
}

func phoneTakeWith(homePath string, route *telegramPhoneRoute, clock phoneClock) (PhoneView, error) {
	return phoneUpdate(homePath, clock, func(entries []ReturnQueueEntry, now time.Time) ([]ReturnQueueEntry, ReturnQueueEntry, error) {
		selected := -1
		closed := phoneJobClosed(homePath)
		for i, e := range entries {
			if e.Phone == nil || e.Status != ReturnQueueQueued || closed(e.WorkID) {
				continue
			}
			state := phoneView(e, now).Status
			if state == "issued" {
				return entries, ReturnQueueEntry{}, nil
			}
			eligible := e.Phone.Phone
			if route != nil {
				eligible = e.Phone.ItemID == route.itemID
			}
			if eligible && state == "open" && selected == -1 {
				selected = i
			}
		}
		if selected == -1 {
			return entries, ReturnQueueEntry{}, nil
		}
		e := entries[selected]
		if route != nil {
			// A broad scope relies on stage validation. Check the exact
			// outgoing line again so a changed record cannot widen it.
			if line := e.Phone.line(e.ID); utf8.RuneCountInString(line) > 420 || strings.ContainsAny(line, "\r\n\u2028\u2029") {
				return entries, ReturnQueueEntry{}, fmt.Errorf("phone line for %s is not one line of at most 420 characters", e.ID)
			}
		}
		if err := authorizePhoneForRoute(homePath, e, "issue_phone_question", true, route, now); err != nil {
			return entries, ReturnQueueEntry{}, err
		}
		// Record before returning the text. An uncertain delivery never
		// resends automatically. The deadline releases the slot.
		e.Phone.IssuedAt = now.UTC().Format(time.RFC3339)
		return entries, e, nil
	})
}

func phoneAnswer(homePath, id, answer, messageID, originalLine string, now time.Time) (PhoneView, error) {
	return phoneAnswerWith(homePath, id, answer, messageID, originalLine, fixedPhoneClock(now))
}

func phoneAnswerWith(homePath, id, answer, messageID, originalLine string, clock phoneClock) (PhoneView, error) {
	if (answer != "yes" && answer != "no") || !providerMessageID.MatchString(messageID) {
		return PhoneView{}, fmt.Errorf("an exact yes or no and provider message id are required")
	}
	return phoneFindUpdate(homePath, id, clock, func(e ReturnQueueEntry, now time.Time) (bool, error) {
		q := e.Phone
		if originalLine != q.line(id) {
			return false, fmt.Errorf("reply does not match the issued question")
		}
		if q.Answer == answer && q.MessageID == messageID && q.Route == "" {
			return false, nil
		}
		if e.Status != ReturnQueueQueued || phoneView(e, now).Status != "issued" {
			return false, fmt.Errorf("question is not open for a reply")
		}
		if err := authorizePhone(homePath, e, "record_phone_answer", false, now); err != nil {
			return false, err
		}
		q.Answer, q.Answered, q.MessageID = answer, now.UTC().Format(time.RFC3339), messageID
		return true, nil
	})
}

func phoneWithdraw(homePath, id, actor string, now time.Time) (PhoneView, error) {
	return phoneWithdrawWith(homePath, id, actor, fixedPhoneClock(now))
}

func phoneWithdrawWith(homePath, id, actor string, clock phoneClock) (PhoneView, error) {
	return phoneFindUpdate(homePath, id, clock, func(e ReturnQueueEntry, now time.Time) (bool, error) {
		if actor != e.Phone.Actor || e.Phone.Answer != "" {
			return false, fmt.Errorf("only the asker can withdraw an unanswered question")
		}
		if e.Phone.Withdrawn != "" {
			return false, nil
		}
		if err := authorizePhone(homePath, e, "withdraw_phone_question", false, now); err != nil {
			return false, err
		}
		e.Phone.Withdrawn = now.UTC().Format(time.RFC3339)
		return true, nil
	})
}

func phoneUpdate(homePath string, clock phoneClock, update func([]ReturnQueueEntry, time.Time) ([]ReturnQueueEntry, ReturnQueueEntry, error)) (PhoneView, error) {
	var view PhoneView
	err := withReturnQueueLock(homePath, func() error {
		now := clock()
		entries, err := readReturnQueue(homePath)
		if err != nil {
			return err
		}
		entries, entry, err := update(entries, now)
		if err != nil || entry.Phone == nil {
			return err
		}
		view = phoneView(entry, now)
		return writeReturnQueue(homePath, entries)
	})
	return view, err
}

func phoneFindUpdate(homePath, id string, clock phoneClock, update func(ReturnQueueEntry, time.Time) (bool, error)) (PhoneView, error) {
	var view PhoneView
	err := withReturnQueueLock(homePath, func() error {
		now := clock()
		entries, err := readReturnQueue(homePath)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.ID == id && e.Phone != nil {
				changed, err := update(e, now)
				if err != nil {
					return err
				}
				view = phoneView(e, now)
				if changed {
					return writeReturnQueue(homePath, entries)
				}
				return nil
			}
		}
		return fmt.Errorf("no phone question %s", id)
	})
	return view, err
}

func authorizePhone(homePath string, e ReturnQueueEntry, action string, external bool, now time.Time) error {
	return authorizePhoneForRoute(homePath, e, action, external, nil, now)
}

type phoneGrantRoute struct {
	capability  string
	destination string
	preview     string
	rollback    string
}

func authorizePhoneForRoute(homePath string, e ReturnQueueEntry, action string, external bool, route *telegramPhoneRoute, now time.Time) error {
	if route == nil {
		return authorizePhoneGrant(homePath, e, action, action+"\x00"+e.Phone.line(e.ID), external, nil, now)
	}
	return authorizePhoneGrant(homePath, e, action, action+"\x00"+e.Phone.line(e.ID), external, &phoneGrantRoute{capability: telegramPhoneCapability, destination: route.destination}, now)
}

func authorizePhoneGrant(homePath string, e ReturnQueueEntry, action, body string, external bool, route *phoneGrantRoute, now time.Time) error {
	store, err := work.Open(homePath)
	if err != nil {
		return err
	}
	intentAt := now
	if external {
		// A refused claim may be authorized through the standard exact-action
		// door. Retrying must refer to the same immutable proposal.
		intentAt, err = time.Parse(time.RFC3339, e.At)
		if err != nil {
			return fmt.Errorf("invalid phone question creation time: %w", err)
		}
	}
	destination := phoneRoute
	if route != nil {
		destination = route.destination
	}
	intent := envelope.ActionIntent{
		Header: envelope.Header{
			SchemaVersion: envelope.SVActionIntent,
			ID:            noticeActionID(e.WorkID, destination, body, intentAt),
			CreatedAt:     intentAt.UTC().Format(time.RFC3339),
			Producer:      envelope.Producer{Kind: "cli", Name: "compound"},
			IDs:           envelope.IDs{WorkID: e.WorkID},
			Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
			Privacy:       "private",
			Risk:          "tier1",
			Uncertainty:   envelope.Uncertainty{Level: "known"},
		},
		Actor: e.Phone.Actor, Capability: "operator_notice.phone", Action: action,
		Target:        envelope.ActionTarget{Kind: "operator_phone_question", ID: e.ID},
		MutationClass: "local_reversible", Reversibility: "easy", BlastRadius: "local",
		Preview: action + " " + e.ID, RollbackPlan: "withdraw unanswered question through its return-queue entry",
	}
	if external {
		intent.Target = envelope.ActionTarget{Kind: "transport", ID: destination}
		intent.Destination = destination
		if route != nil {
			intent.Capability = route.capability
			intent.Target = envelope.ActionTarget{Kind: "operator_phone_question", ID: e.ID}
		}
		intent.MutationClass, intent.Reversibility = "external_side_effect", "irreversible"
		intent.RollbackPlan = "withdraw the recorded choice and let the sent message expire"
		if route != nil && route.preview != "" {
			intent.Preview, intent.RollbackPlan = route.preview, route.rollback
		}
	}
	record, err := store.EvaluateAndRecordAction(e.WorkID, intent, now)
	if err != nil {
		return err
	}
	if !record.Recorded {
		return fmt.Errorf("phone %s refused for %s by %s (%s)", action, intent.ID, record.Decision.ID, record.Decision.Outcome)
	}
	return nil
}

func runPhoneCLI(homePath string, args []string, stdout, stderr io.Writer, now time.Time) int {
	return runPhoneCLIWith(homePath, args, stdout, stderr, fixedPhoneClock(now))
}

func runPhoneCLIWith(homePath string, args []string, stdout, stderr io.Writer, clock phoneClock) int {
	const usage = "usage: compound notice return-queue phone stage WORK ACTOR FILE | list | take [--telegram-scope SCOPE ADAPTER ITEM] | reply ID yes|no MESSAGE_ID ORIGINAL_LINE | reply --device-scope SCOPE ID yes|no RECEIPT SIGNED_AT SIGNATURE_B64 | verify --device-scope SCOPE ID | check [--device-scope SCOPE] ID | nudge --telegram-scope SCOPE ADAPTER ID MESSAGE_ID ORIGINAL_LINE | withdraw ID ACTOR (Telegram scope v0.1 lists items; v0.2 covers every staged question until not_after; a device scope v0.2 names one paired device and its P-256 public key until not_after, and each device answer carries that key's signature)"
	var view PhoneView
	var err error
	switch {
	case len(args) == 1 && args[0] == "list":
		var views []PhoneView
		views, err = ReadPhoneQuestions(homePath, clock())
		if err == nil {
			if views == nil {
				views = []PhoneView{}
			}
			return writeJSON(stdout, stderr, views)
		}
	case len(args) == 4 && args[0] == "stage":
		var data []byte
		data, err = os.ReadFile(args[3])
		if err == nil {
			var question PhoneQuestion
			if err = json.Unmarshal(data, &question); err == nil {
				view, err = phoneStageWith(homePath, args[1], args[2], question, clock)
			}
		}
	case (len(args) == 1 || len(args) == 5 && args[1] == "--telegram-scope") && args[0] == "take":
		if len(args) == 1 {
			view, err = phoneTakeWith(homePath, nil, clock)
		} else if route, routeErr := loadTelegramPhoneRoute(args[2], args[3], args[4], clock()); routeErr != nil {
			err = routeErr
		} else {
			view, err = phoneTakeWith(homePath, &route, clock)
		}
		if err == nil {
			if view.ID != "" {
				fmt.Fprintln(stdout, view.Line)
			}
			return 0
		}
	case len(args) == 7 && args[0] == "nudge" && args[1] == "--telegram-scope":
		var hint string
		if hint, err = phoneNudge(homePath, args[2], args[3], args[4], args[5], args[6], clock()); err == nil {
			fmt.Fprintln(stdout, hint)
			return 0
		}
	case len(args) == 8 && args[0] == "reply" && args[1] == "--device-scope":
		if route, routeErr := loadDevicePhoneRoute(args[2]); routeErr != nil {
			err = routeErr
		} else {
			view, err = phoneDeviceAnswer(homePath, route, args[3], args[4], args[5], args[6], args[7], clock)
		}
	case len(args) == 4 && args[0] == "verify" && args[1] == "--device-scope":
		return runDeviceVerify(homePath, args[2], args[3], stdout, stderr)
	case len(args) == 2 && args[0] == "check":
		return runAnswerCheck(homePath, args[1], "", stdout, stderr)
	case len(args) == 4 && args[0] == "check" && args[1] == "--device-scope":
		return runAnswerCheck(homePath, args[3], args[2], stdout, stderr)
	case len(args) == 5 && args[0] == "reply":
		view, err = phoneAnswerWith(homePath, args[1], args[2], args[3], args[4], clock)
	case len(args) == 3 && args[0] == "withdraw":
		view, err = phoneWithdrawWith(homePath, args[1], args[2], clock)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return writeJSON(stdout, stderr, view)
}

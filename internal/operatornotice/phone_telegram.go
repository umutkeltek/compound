package operatornotice

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"time"
)

const telegramPhoneCapability = "operator_notice.phone.telegram.inbox"

const (
	// v0.1 names the exact item IDs the grant covers.
	telegramScopeListed = "compound.telegram_phone_scope.v0.1"
	// v0.2 covers every question staged on the return queue, for one chat,
	// until NotAfter. Each question still passes stage validation (one
	// yes/no line of at most 420 characters, one per item) and is checked
	// again before it is issued.
	telegramScopeStaged = "compound.telegram_phone_scope.v0.2"
)

// The recipient, the sender digest and the item list (v0.1) or end time
// (v0.2) are part of the policy destination. Changing any byte of the
// approved scope requires a new grant.
type telegramPhoneScope struct {
	SchemaVersion string   `json:"schema_version"`
	ChatID        string   `json:"chat_id"`
	AdapterDigest string   `json:"adapter_sha256"`
	ItemIDs       []string `json:"item_ids,omitempty"`
	NotAfter      string   `json:"not_after,omitempty"`
}

type telegramPhoneRoute struct {
	itemID      string
	destination string
}

func loadTelegramPhoneRoute(scopePath, adapterPath, itemID string, now time.Time) (telegramPhoneRoute, error) {
	body, err := os.ReadFile(scopePath)
	if err != nil {
		return telegramPhoneRoute{}, err
	}
	var scope telegramPhoneScope
	if err := json.Unmarshal(body, &scope); err != nil {
		return telegramPhoneRoute{}, err
	}
	if !providerMessageID.MatchString(scope.ChatID) {
		return telegramPhoneRoute{}, fmt.Errorf("a versioned scope for one private Telegram chat is required")
	}
	if !phoneItemID.MatchString(itemID) {
		return telegramPhoneRoute{}, fmt.Errorf("phone item is outside the approved Telegram list")
	}
	switch scope.SchemaVersion {
	case telegramScopeListed:
		if scope.NotAfter != "" || !slices.Contains(scope.ItemIDs, itemID) {
			return telegramPhoneRoute{}, fmt.Errorf("phone item is outside the approved Telegram list")
		}
	case telegramScopeStaged:
		end, err := time.Parse(time.RFC3339, scope.NotAfter)
		if err != nil || len(scope.ItemIDs) != 0 {
			return telegramPhoneRoute{}, fmt.Errorf("a staged-question scope needs an RFC3339 end time and no item list")
		}
		if !now.Before(end) {
			return telegramPhoneRoute{}, fmt.Errorf("the approved Telegram scope ended at %s", scope.NotAfter)
		}
	default:
		return telegramPhoneRoute{}, fmt.Errorf("a versioned scope for one private Telegram chat is required")
	}
	adapter, err := os.ReadFile(adapterPath)
	if err != nil {
		return telegramPhoneRoute{}, err
	}
	if fmt.Sprintf("%x", sha256.Sum256(adapter)) != scope.AdapterDigest {
		return telegramPhoneRoute{}, fmt.Errorf("Telegram sender does not match the approved adapter")
	}
	return telegramPhoneRoute{itemID: itemID, destination: fmt.Sprintf("telegram:private:%s:inbox:%x", scope.ChatID, sha256.Sum256(body))}, nil
}

// TelegramReplyFormatHint is the only text a nudge returns.
const TelegramReplyFormatHint = "Reply with just yes or no."

// phoneNudge authorizes one short format reminder for an issued question
// whose direct reply was not a clean yes or no. It uses the same scope,
// pinned sender and standing grant as the question. The action id is fixed
// per question, so each question gets at most one reminder. The queue is not
// changed and the question keeps its deadline and default.
func phoneNudge(homePath, scopePath, adapterPath, id, messageID, originalLine string, now time.Time) (string, error) {
	if !providerMessageID.MatchString(messageID) {
		return "", fmt.Errorf("a provider message id is required")
	}
	entries, err := readReturnQueue(homePath)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.ID != id || e.Phone == nil {
			continue
		}
		if originalLine != e.Phone.line(id) {
			return "", fmt.Errorf("reply does not match the issued question")
		}
		if e.Status != ReturnQueueQueued || phoneView(e, now).Status != "issued" {
			return "", fmt.Errorf("question is not open for a reply")
		}
		route, err := loadTelegramPhoneRoute(scopePath, adapterPath, e.Phone.ItemID, now)
		if err != nil {
			return "", err
		}
		if err := authorizePhoneForRoute(homePath, e, "remind_phone_reply_format", true, &route, now); err != nil {
			return "", err
		}
		return TelegramReplyFormatHint, nil
	}
	return "", fmt.Errorf("no phone question %s", id)
}

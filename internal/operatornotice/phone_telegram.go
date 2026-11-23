package operatornotice

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
)

const telegramPhoneCapability = "operator_notice.phone.telegram.inbox"

// The recipient and exact list of item IDs are part of the policy destination.
// Changing any byte of the approved scope requires a new grant.
type telegramPhoneScope struct {
	SchemaVersion string   `json:"schema_version"`
	ChatID        string   `json:"chat_id"`
	AdapterDigest string   `json:"adapter_sha256"`
	ItemIDs       []string `json:"item_ids"`
}

type telegramPhoneRoute struct {
	itemID      string
	destination string
}

func loadTelegramPhoneRoute(scopePath, adapterPath, itemID string) (telegramPhoneRoute, error) {
	body, err := os.ReadFile(scopePath)
	if err != nil {
		return telegramPhoneRoute{}, err
	}
	var scope telegramPhoneScope
	if err := json.Unmarshal(body, &scope); err != nil {
		return telegramPhoneRoute{}, err
	}
	if scope.SchemaVersion != "compound.telegram_phone_scope.v0.1" || !providerMessageID.MatchString(scope.ChatID) {
		return telegramPhoneRoute{}, fmt.Errorf("a versioned scope for one private Telegram chat is required")
	}
	if !phoneItemID.MatchString(itemID) || !slices.Contains(scope.ItemIDs, itemID) {
		return telegramPhoneRoute{}, fmt.Errorf("phone item is outside the approved Telegram list")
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

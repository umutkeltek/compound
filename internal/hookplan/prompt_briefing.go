package hookplan

import (
	"strings"

	"compound/internal/home"
)

func PromptBriefingEnabled(homePath string) bool {
	if strings.TrimSpace(homePath) == "" {
		return false
	}
	cfg, _, err := home.LoadHomeConfig(homePath)
	return err == nil && cfg.PromptBriefing
}

package skills

import (
	"encoding/json"
	"os"
	"testing"
)

func TestRepositoryMarketplaceServesThePluginWithTheProgramsVersion(t *testing.T) {
	data, err := os.ReadFile("../.claude-plugin/marketplace.json")
	if err != nil {
		t.Fatal(err)
	}
	var market struct {
		Name  string `json:"name"`
		Owner struct {
			Name  string `json:"name"`
			URL   string `json:"url"`
			Email string `json:"email"`
		} `json:"owner"`
		Plugins []map[string]any `json:"plugins"`
	}
	if err := json.Unmarshal(data, &market); err != nil {
		t.Fatal(err)
	}
	if market.Name != "compound" || market.Owner.Name != "Compound" || market.Owner.URL != "https://github.com/umutkeltek/compound" || market.Owner.Email != "" {
		t.Fatalf("marketplace %q owner %+v: the owner is the project and its repository address", market.Name, market.Owner)
	}
	if len(market.Plugins) != 1 || market.Plugins[0]["name"] != "compound" || market.Plugins[0]["source"] != "./plugins/compound" {
		t.Fatalf("the marketplace serves exactly the compound plugin from ./plugins/compound: %v", market.Plugins)
	}
	for _, field := range []string{"version", "skills", "hooks", "author"} {
		if _, ok := market.Plugins[0][field]; ok {
			t.Fatalf("the marketplace entry must not set %q: plugin.json (whose version is the program's) decides", field)
		}
	}
}

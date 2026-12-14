package product

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const StoreAppsMapRel = "private/asc-products.json"

const (
	storeIDReleaseIdentity = "release_identity"
	storeIDPrivateMap      = "private_map"
	storeIDLedgerRef       = "ledger_reference"
	storeIDRegistry        = "registry_identifier"
)

type storeAppClaim struct {
	group   *growthGroup
	product string
	source  string
}

func storeAppIdentity(homePath string, signals []Signal, groups []*growthGroup, resolve, lookup func(string) *growthGroup) (map[string][]storeAppClaim, error) {
	out := map[string][]storeAppClaim{}
	add := func(id string, c storeAppClaim) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		for _, have := range out[id] {
			if have.group == c.group && have.source == c.source && have.product == c.product {
				return
			}
		}
		out[id] = append(out[id], c)
	}
	for _, g := range groups {
		for _, id := range g.releaseAppIDs {
			add(id, storeAppClaim{group: g, source: storeIDReleaseIdentity})
		}
	}
	mapped, err := loadStoreAppsMap(homePath)
	if err != nil {
		return nil, err
	}
	for _, m := range mapped {
		add(m.appID, storeAppClaim{group: lookup(m.product), product: m.product, source: storeIDPrivateMap})
	}
	for _, s := range signals {
		for _, ref := range s.EvidenceRefs {
			m := growthASCAppRefRE.FindStringSubmatch(strings.TrimSpace(ref))
			if m == nil {
				continue
			}
			if g := resolve(s.ProductID); g != nil {
				add(m[1], storeAppClaim{group: g, source: storeIDLedgerRef})
			}
		}
	}
	for _, g := range groups {
		for _, token := range growthSortedKeys(g.tokens) {
			if token != "" && strings.Trim(token, "0123456789") == "" {
				add(token, storeAppClaim{group: g, source: storeIDRegistry})
			}
		}
	}
	return out, nil
}

func storeAppGroups(identity map[string][]storeAppClaim) map[string]map[*growthGroup]bool {
	out := map[string]map[*growthGroup]bool{}
	for id, claims := range identity {
		for _, c := range claims {
			if c.group == nil {
				continue
			}
			if out[id] == nil {
				out[id] = map[*growthGroup]bool{}
			}
			out[id][c.group] = true
		}
	}
	return out
}

func linkedAppIDs(identity map[string][]storeAppClaim, g *growthGroup) []string {
	var out []string
	for id, set := range storeAppGroups(identity) {
		if len(set) == 1 && set[g] {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

type storeAppsMapEntry struct{ appID, product, inAppEvents string }

func loadStoreAppsMap(homePath string) ([]storeAppsMapEntry, error) {
	raw, err := os.ReadFile(filepath.Join(homePath, filepath.FromSlash(StoreAppsMapRel)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []map[string]json.RawMessage
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, fmt.Errorf("%s: %w", StoreAppsMapRel, err)
		}
	} else {
		var doc struct {
			Apps []map[string]json.RawMessage `json:"apps"`
		}
		if err := json.Unmarshal(trimmed, &doc); err != nil {
			return nil, fmt.Errorf("%s: %w", StoreAppsMapRel, err)
		}
		list = doc.Apps
	}
	var out []storeAppsMapEntry
	for _, e := range list {
		appID := jsonScalar(e, "asc_app_id", "app_id", "apple_identifier")
		product := jsonScalar(e, "product_id", "product")
		if appID != "" && product != "" {
			out = append(out, storeAppsMapEntry{appID: appID, product: product, inAppEvents: jsonScalar(e, "in_app_events")})
		}
	}
	return out, nil
}

func jsonScalar(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		var n json.Number
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if dec.Decode(&n) == nil && n.String() != "" {
			return n.String()
		}
	}
	return ""
}

type StoreAppLink struct {
	AppID     string   `json:"app_id"`
	Status    string   `json:"status"`
	ProductID string   `json:"product_id"`
	Sources   []string `json:"sources"`
	Claims    []string `json:"claims"`
	SeenIn    []string `json:"seen_in"`
}

type StoreReportIdentity struct {
	Apps               []StoreAppLink `json:"apps"`
	Linked             int            `json:"linked"`
	AppsWithoutProduct []string       `json:"apps_without_product"`
	Conflicts          []string       `json:"conflicts"`
	ProductsWithoutApp []string       `json:"products_without_app"`
}

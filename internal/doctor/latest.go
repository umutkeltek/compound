package doctor

import "time"

func LatestByAlias(byKey map[string]time.Time, alias map[string]string) map[string]time.Time {
	out := map[string]time.Time{}
	for key, t := range byKey {
		name, ok := alias[key]
		if !ok || name == "" {
			continue
		}
		if cur, seen := out[name]; !seen || t.After(cur) {
			out[name] = t
		}
	}
	return out
}

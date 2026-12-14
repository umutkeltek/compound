package doctor

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func TestProbeHooksLimitsConcurrencyAndKeepsOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := []string{"late", "first", "second", "third", "fourth", "fifth", "sixth"}
		start := time.Now()
		got := ProbeHooks(keys, func(key string) string {
			if key == "late" {
				time.Sleep(2 * time.Second)
			}
			time.Sleep(time.Second)
			return key
		})
		if !slices.Equal(got, keys) {
			t.Fatalf("got %v, want %v", got, keys)
		}
		if elapsed := time.Since(start); elapsed != 3*time.Second {
			t.Fatalf("probes finished in %s, want 3s", elapsed)
		}
		for count := 4; count <= 5; count++ {
			start = time.Now()
			ProbeHooks(keys[:count], func(string) string { time.Sleep(time.Second); return "" })
			want := time.Duration(count-3) * time.Second
			if elapsed := time.Since(start); elapsed != want {
				t.Fatalf("%d probes took %s, want %s", count, elapsed, want)
			}
		}
	})
}

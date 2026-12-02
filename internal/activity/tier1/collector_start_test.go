package tier1

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"compound/internal/activity/tier1/source"
	"compound/internal/adapter/awstream"
)

type invalidCollectorSource struct{ recordingSource }

func (*invalidCollectorSource) ContentFreeInvariant() error { return errors.New("fixture rejected") }

func TestCollectorChecksSourcesBeforeReadingActivity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("collector read activity after a source failed its startup check")
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()
	registry := source.NewRegistryFromSources(&invalidCollectorSource{recordingSource{bundle: "example.invalid"}})
	collector := newCollectorWithDeps(awstream.NewClient(server.URL), registry, t.TempDir(), time.Now)
	report := collector.Run(context.Background(), time.Minute)
	if !report.Failed || !strings.Contains(report.Reason, "example.invalid") {
		t.Fatalf("startup failure missing from report: %+v", report)
	}
}

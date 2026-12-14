package product

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	ascAcquisitionFirstTimeDownloadType = "first-time download"

	ascAcquisitionPaidShareMetric = "paid_download_share"
)

type ASCAcquisitionSignalOptions struct {
	ProductID    string
	AppID        string
	Metric       string
	BeforeWindow string
	AfterWindow  string
	ChangeEvent  string
}

type ascAcquisitionRow struct {
	Date            string
	AppleIdentifier string
	DownloadType    string
	SourceType      string
	Campaign        string
	Counts          float64
}

func (r ascAcquisitionRow) isFirstTimeDownload() bool {
	return strings.EqualFold(strings.TrimSpace(r.DownloadType), ascAcquisitionFirstTimeDownloadType)
}

func (r ascAcquisitionRow) isPaid() bool {
	return strings.TrimSpace(r.Campaign) != ""
}

var ascAcquisitionRequiredColumns = []string{
	"Date",
	"App Apple Identifier",
	"Download Type",
	"Counts",
}

type ascAcquisitionAggregate struct {
	Value float64
	Rows  int
}

func LoadASCAcquisitionSignal(path string, opts ASCAcquisitionSignalOptions) (SignalDocument, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return SignalDocument{}, err
	}
	rows, hasCampaign, err := parseASCAcquisitionRows(b, path)
	if err != nil {
		return SignalDocument{}, err
	}
	return adaptASCAcquisitionSignal(rows, hasCampaign, opts)
}

func parseASCAcquisitionRows(b []byte, source string) ([]ascAcquisitionRow, bool, error) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(string(b)), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return nil, false, fmt.Errorf("ASC acquisition report %s is empty", source)
	}
	index := map[string]int{}
	for i, name := range strings.Split(lines[0], "\t") {
		index[strings.TrimSpace(name)] = i
	}
	for _, required := range ascAcquisitionRequiredColumns {
		if _, ok := index[required]; !ok {
			return nil, false, fmt.Errorf("ASC acquisition report %s missing required column %q", source, required)
		}
	}
	_, hasCampaign := index["Campaign"]

	field := func(cols []string, name string) string {
		at, ok := index[name]
		if !ok || at >= len(cols) {
			return ""
		}
		return strings.TrimSpace(cols[at])
	}

	var rows []ascAcquisitionRow
	for i, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		row := ascAcquisitionRow{
			Date:            field(cols, "Date"),
			AppleIdentifier: field(cols, "App Apple Identifier"),
			DownloadType:    field(cols, "Download Type"),
			SourceType:      field(cols, "Source Type"),
			Campaign:        field(cols, "Campaign"),
		}
		if row.AppleIdentifier == "" || row.Date == "" {
			return nil, false, fmt.Errorf("ASC acquisition report %s line %d missing App Apple Identifier/Date", source, i+2)
		}
		raw := field(cols, "Counts")
		if raw == "" {
			return nil, false, fmt.Errorf("ASC acquisition report %s line %d has empty Counts", source, i+2)
		}
		count, err := strconv.ParseFloat(strings.ReplaceAll(raw, ",", ""), 64)
		if err != nil {
			return nil, false, fmt.Errorf("ASC acquisition report %s line %d Counts %q: %w", source, i+2, raw, err)
		}
		row.Counts = count
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, false, fmt.Errorf("ASC acquisition report %s has no data rows", source)
	}
	return rows, hasCampaign, nil
}

func adaptASCAcquisitionSignal(rows []ascAcquisitionRow, hasCampaign bool, opts ASCAcquisitionSignalOptions) (SignalDocument, error) {
	productID := strings.TrimSpace(opts.ProductID)
	appID := strings.TrimSpace(opts.AppID)
	metric := strings.TrimSpace(opts.Metric)
	changeEvent := strings.TrimSpace(opts.ChangeEvent)
	if productID == "" || appID == "" || metric == "" || changeEvent == "" {
		return SignalDocument{}, fmt.Errorf("ASC acquisition signal requires product, app id, metric and change event")
	}
	beforeRange, err := parseDateRange(opts.BeforeWindow)
	if err != nil {
		return SignalDocument{}, fmt.Errorf("ASC acquisition before window: %w", err)
	}
	afterRange, err := parseDateRange(opts.AfterWindow)
	if err != nil {
		return SignalDocument{}, fmt.Errorf("ASC acquisition after window: %w", err)
	}
	before, err := aggregateASCAcquisitionWindow(rows, hasCampaign, appID, metric, beforeRange)
	if err != nil {
		return SignalDocument{}, err
	}
	after, err := aggregateASCAcquisitionWindow(rows, hasCampaign, appID, metric, afterRange)
	if err != nil {
		return SignalDocument{}, err
	}
	metricName := canonicalMetricName("app_store_connect", metric)
	sourceRef := "asc:acquisition:" + appID + ":" + beforeRange.Raw + ":" + afterRange.Raw
	confounders := []string{
		"explicit window comparison; causality not implied",
		"counts only first-time downloads; redownloads and updates are excluded and never contribute",
		"paid attribution is read from the report's campaign column, so paid installs that the report leaves unattributed are counted as organic",
		"the report attributes downloads, never spend; cost per install cannot be derived from this source alone",
	}
	evidenceRefs := compact([]string{
		"asc:acquisition:" + appID,
		"asc:acquisition:metric:" + normalizeIDPart(metric),
		"asc:acquisition:before:" + beforeRange.Raw,
		"asc:acquisition:after:" + afterRange.Raw,
		fmt.Sprintf("asc:acquisition:before_first_time_download_rows:%d", before.Rows),
		fmt.Sprintf("asc:acquisition:after_first_time_download_rows:%d", after.Rows),
		"asc:acquisition:before_value:" + shortFloat(before.Value),
		"asc:acquisition:after_value:" + shortFloat(after.Value),
	})
	return SignalDocument{
		SchemaVersion: SignalSchemaVersion,
		Source: SignalSource{
			Kind: "app_store_connect",
			Ref:  sourceRef,
		},
		Signal: Signal{
			ID:          stableID("sig_", productID, "app_store_connect", appID, metricName, beforeRange.Raw, afterRange.Raw, changeEvent),
			ProductID:   productID,
			Surface:     "app_store",
			ChangeEvent: changeEvent,
			MetricName:  metricName,
			Before:      before.Value,
			After:       after.Value,
			Window:      "before " + beforeRange.Raw + "; after " + afterRange.Raw,
			Confidence:  0.6,
			Confounders: confounders,
			Interpretations: []Interpretation{{
				Lens:  "provider_window_comparison",
				Claim: "records an explicit before/after acquisition comparison without causal attribution",
			}},
			NextAction:   "Use as product feedback evidence; do not infer causality without a reviewed hypothesis.",
			EvidenceRefs: evidenceRefs,
			ObservedAt:   afterRange.End.Format("2006-01-02") + "T00:00:00Z",
		},
		EvidenceRefs: evidenceRefs,
	}, nil
}

func aggregateASCAcquisitionWindow(rows []ascAcquisitionRow, hasCampaign bool, appID, metric string, window dateRange) (ascAcquisitionAggregate, error) {
	normalizedMetric := normalizeIDPart(metric)
	needsCampaign := normalizedMetric == "paid_first_time_downloads" ||
		normalizedMetric == "organic_first_time_downloads" ||
		normalizedMetric == ascAcquisitionPaidShareMetric
	if needsCampaign && !hasCampaign {
		return ascAcquisitionAggregate{}, fmt.Errorf("ASC acquisition metric %q requires a Campaign column; export does not carry one", metric)
	}
	switch normalizedMetric {
	case "first_time_downloads", "paid_first_time_downloads", "organic_first_time_downloads", ascAcquisitionPaidShareMetric:
	default:
		return ascAcquisitionAggregate{}, fmt.Errorf("ASC acquisition metric %q unsupported", metric)
	}

	var out ascAcquisitionAggregate
	var paidSum, totalSum float64
	for _, row := range rows {
		if strings.TrimSpace(row.AppleIdentifier) != appID {
			continue
		}
		if !row.isFirstTimeDownload() {
			continue
		}
		day, err := time.Parse("2006-01-02", strings.TrimSpace(row.Date))
		if err != nil {
			return ascAcquisitionAggregate{}, fmt.Errorf("ASC acquisition row date %q: %w", row.Date, err)
		}
		if day.Before(window.Start) || day.After(window.End) {
			continue
		}
		out.Rows++
		totalSum += row.Counts
		if row.isPaid() {
			paidSum += row.Counts
		}
	}
	if out.Rows == 0 {
		return ascAcquisitionAggregate{}, fmt.Errorf("ASC acquisition report has no first-time download rows for app %s in window %s", appID, window.Raw)
	}
	switch normalizedMetric {
	case "first_time_downloads":
		out.Value = totalSum
	case "paid_first_time_downloads":
		out.Value = paidSum
	case "organic_first_time_downloads":
		out.Value = totalSum - paidSum
	case ascAcquisitionPaidShareMetric:
		if totalSum == 0 {
			return ascAcquisitionAggregate{}, fmt.Errorf("ASC acquisition report has zero first-time downloads for app %s in window %s; cannot compute paid share", appID, window.Raw)
		}
		out.Value = paidSum / totalSum
	}
	return out, nil
}

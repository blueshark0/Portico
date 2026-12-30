package infrastructure

import (
	"testing"

	"portico/internal/routing/domain"
)

func TestKimiAccountUsageSupportsOnlyOfficialHTTPSHost(t *testing.T) {
	adapter := NewKimiAccountUsageAdapter()
	tests := []struct {
		baseURL string
		want    bool
	}{
		{"https://api.kimi.com/coding", true},
		{"https://api.kimi.com:443/anthropic", true},
		{"https://API.KIMI.COM/coding", true},
		{"http://api.kimi.com/coding", false},
		{"https://api.kimi.com:8443/coding", false},
		{"https://api.kimi.com./coding", false},
		{"https://api.kimi.com.evil.example/coding", false},
		{"https://evil.example@api.kimi.com/coding", false},
		{"https://api.moonshot.cn/anthropic", false},
		{"not a url", false},
	}
	for _, tt := range tests {
		if got := adapter.Supports(tt.baseURL); got != tt.want {
			t.Errorf("Supports(%q) = %v, want %v", tt.baseURL, got, tt.want)
		}
	}
}

func TestParseKimiAccountUsageNewPlan(t *testing.T) {
	body := []byte(`{
		"usages": {
			"limit_5h": {"used_ratio": 0.3225, "reset_time": "2026-11-23T18:30:00+08:00"},
			"limit_7d": {"used_ratio": 0.1, "reset_time": "2026-11-26T20:00:00+08:00"},
			"limit_month_total": {"used_ratio": "0.614", "reset_time": "2026-12-05T00:00:00+08:00"},
			"limit_month_code": {"used_ratio": 0.1875, "reset_time": "2026-12-05T00:00:00+08:00"}
		},
		"limits": [{
			"window": {"duration": "5", "timeUnit": "TIME_UNIT_HOUR"},
			"detail": {"limit": "2000", "used": "760", "remaining": "1240", "resetTime": "2026-11-23T18:30:00+08:00"}
		}]
	}`)
	snapshot, err := parseKimiAccountUsage(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if snapshot.SummaryMetricID != "window_5h" || len(snapshot.Ratios) != 4 || len(snapshot.Counters) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
	wantOrder := []string{"window_5h", "window_7d", "month_total", "month_code"}
	for index, id := range wantOrder {
		if snapshot.Ratios[index].ID != id {
			t.Fatalf("ratio order = %+v", snapshot.Ratios)
		}
	}
	if snapshot.Ratios[0].UsedRatio != 0.3225 || snapshot.Ratios[0].ResetAt != "2026-11-23T10:30:00Z" {
		t.Fatalf("first ratio = %+v", snapshot.Ratios[0])
	}
	counter := snapshot.Counters[0]
	if counter.ID != "request_count" || counter.Unit != "requests" || counter.WindowDuration != 5 || counter.WindowTimeUnit != "HOUR" {
		t.Fatalf("counter = %+v", counter)
	}
	if counter.Remaining == nil || *counter.Remaining != 1240 || counter.Limit == nil || *counter.Limit != 2000 {
		t.Fatalf("counter values = %+v", counter)
	}
}

func TestParseKimiAccountUsageOldPlanOmitsDuplicateLegacyCounter(t *testing.T) {
	body := []byte(`{
		"usages": {
			"limit_5h": {"used_ratio": 0.468, "reset_time": "2026-11-23T16:30:00+08:00"},
			"limit_7d": {"used_ratio": 0.7215, "reset_time": "2026-11-26T20:00:00+08:00"}
		},
		"usage": {"remaining": "280", "limit": "1000", "resetTime": "2026-11-26T20:00:00+08:00"}
	}`)
	snapshot, err := parseKimiAccountUsage(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if snapshot.SummaryMetricID != "window_7d" || len(snapshot.Ratios) != 2 || len(snapshot.Counters) != 0 {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
}

func TestParseKimiAccountUsageLegacyCounterFallback(t *testing.T) {
	body := []byte(`{
		"usage": {"remaining": "680", "limit": "1000", "resetTime": "2026-11-26T20:00:00+08:00"}
	}`)
	snapshot, err := parseKimiAccountUsage(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if snapshot.SummaryMetricID != "legacy_count" || len(snapshot.Ratios) != 0 || len(snapshot.Counters) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snapshot)
	}
	counter := snapshot.Counters[0]
	if counter.ID != "legacy_count" || counter.Unit != "count" || counter.Remaining == nil || *counter.Remaining != 680 {
		t.Fatalf("legacy counter = %+v", counter)
	}
	if counter.Used == nil || *counter.Used != 320 {
		t.Fatalf("derived used = %v, want 320", counter.Used)
	}
}

func TestParseKimiAccountUsageNormalizesNumericTimestamps(t *testing.T) {
	body := []byte(`{
		"usages": {"limit_5h": {"used_ratio": 0, "reset_time": 1760000000}},
		"limits": [{"window": {"duration": 30, "timeUnit": "MINUTE"}, "detail": {"limit": 100, "used": 25, "resetTime": 1760000000000}}]
	}`)
	snapshot, err := parseKimiAccountUsage(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if snapshot.Ratios[0].ResetAt == "" || snapshot.Counters[0].ResetAt == "" {
		t.Fatalf("timestamps not parsed: %+v", snapshot)
	}
	counter := snapshot.Counters[0]
	if counter.Remaining == nil || *counter.Remaining != 75 || counter.WindowTimeUnit != "MINUTE" {
		t.Fatalf("counter = %+v", counter)
	}
}

func TestParseKimiAccountUsageOmitsInvalidMetricsAndClampsRatio(t *testing.T) {
	body := []byte(`{
		"usages": {
			"limit_5h": {"used_ratio": "not-a-number"},
			"limit_7d": {"used_ratio": 1.4, "reset_time": "invalid"},
			"limit_month_total": {"used_ratio": -0.2}
		},
		"limits": [
			{"detail": {"limit": "bad", "remaining": 10}},
			{"detail": {"limit": 0, "remaining": 0}}
		]
	}`)
	snapshot, err := parseKimiAccountUsage(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(snapshot.Ratios) != 2 || snapshot.Ratios[0].UsedRatio != 1 || snapshot.Ratios[1].UsedRatio != 0 {
		t.Fatalf("ratios = %+v", snapshot.Ratios)
	}
	if snapshot.Ratios[0].ResetAt != "" {
		t.Fatalf("invalid reset time should be omitted: %+v", snapshot.Ratios[0])
	}
	if len(snapshot.Counters) != 1 || snapshot.Counters[0].Limit == nil || *snapshot.Counters[0].Limit != 0 {
		t.Fatalf("valid zero counter must survive: %+v", snapshot.Counters)
	}
}

func TestParseKimiAccountUsageEmptyAndInvalidResponse(t *testing.T) {
	snapshot, err := parseKimiAccountUsage([]byte(`{"unknown": {}}`))
	if err != nil {
		t.Fatalf("empty parse: %v", err)
	}
	if len(snapshot.Ratios) != 0 || len(snapshot.Counters) != 0 || snapshot.SummaryMetricID != "" {
		t.Fatalf("unexpected empty snapshot: %+v", snapshot)
	}
	if _, err := parseKimiAccountUsage([]byte(`not-json`)); err == nil {
		t.Fatal("expected invalid response error")
	} else if usageErr, ok := err.(*domain.AccountUsageError); !ok || usageErr.Code != domain.AccountUsageErrorInvalidResponse {
		t.Fatalf("error = %T %v", err, err)
	}
}

func TestParseKimiAccountUsageQuotedTimestamps(t *testing.T) {
	snapshot, err := parseKimiAccountUsage([]byte(`{
		"usages": {
			"limit_5h": {"used_ratio": 0, "reset_time": " 1704067200.75 "},
			"limit_7d": {"used_ratio": 0, "reset_time": "1704067200123"},
			"limit_month_total": {"used_ratio": 0, "reset_time": "1e20"},
			"limit_month_code": {"used_ratio": 0, "reset_time": " "}
		}
	}`))
	if err != nil || len(snapshot.Ratios) != 4 {
		t.Fatalf("ratios = %+v, err = %v", snapshot.Ratios, err)
	}
	for i, want := range []string{"2024-01-01T00:00:00Z", "2024-01-01T00:00:00Z", "", ""} {
		if got := snapshot.Ratios[i].ResetAt; got != want {
			t.Fatalf("ratio %d reset time = %q, want %q", i, got, want)
		}
	}
}

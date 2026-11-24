package infrastructure

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"portico/internal/routing/domain"
)

type kimiFlexibleNumber struct {
	Value float64
	Valid bool
}

func (n *kimiFlexibleNumber) UnmarshalJSON(data []byte) error {
	n.Valid = false
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		return nil
	}
	if raw[0] == '"' {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		raw = strings.TrimSpace(text)
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}
	n.Value = value
	n.Valid = true
	return nil
}

type kimiTimestamp struct {
	Value string
}

func (t *kimiTimestamp) UnmarshalJSON(data []byte) error {
	t.Value = ""
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		return nil
	}
	quoted := raw[0] == '"'
	if quoted {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return err
		}
		raw = strings.TrimSpace(text)
	}
	if raw == "" {
		return nil
	}

	if !quoted {
		return t.setNumeric(raw)
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		t.Value = parsed.UTC().Format(time.RFC3339)
		return nil
	}
	// 兼容把秒/毫秒时间戳放在字符串里的响应。
	return t.setNumeric(raw)
}

func (t *kimiTimestamp) setNumeric(raw string) error {
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return nil
	}
	var parsed time.Time
	if value < 1e12 {
		if value > math.MaxInt64/1000 {
			return nil
		}
		seconds := int64(value)
		nanoseconds := int64((value - float64(seconds)) * float64(time.Second))
		parsed = time.Unix(seconds, nanoseconds)
	} else {
		if value > math.MaxInt64 {
			return nil
		}
		parsed = time.UnixMilli(int64(value))
	}
	if parsed.Year() < 1970 || parsed.Year() > 9999 {
		return nil
	}
	t.Value = parsed.UTC().Format(time.RFC3339)
	return nil
}

type kimiRatioWindow struct {
	UsedRatio kimiFlexibleNumber `json:"used_ratio"`
	ResetTime kimiTimestamp      `json:"reset_time"`
}

type kimiCounterDetail struct {
	Limit     kimiFlexibleNumber `json:"limit"`
	Used      kimiFlexibleNumber `json:"used"`
	Remaining kimiFlexibleNumber `json:"remaining"`
	ResetTime kimiTimestamp      `json:"resetTime"`
}

type kimiLimitWindow struct {
	Duration kimiFlexibleNumber `json:"duration"`
	TimeUnit string             `json:"timeUnit"`
}

type kimiLimitItem struct {
	Window kimiLimitWindow   `json:"window"`
	Detail kimiCounterDetail `json:"detail"`
}

type kimiAccountUsageResponse struct {
	Usages struct {
		Limit5h         *kimiRatioWindow `json:"limit_5h"`
		Limit7d         *kimiRatioWindow `json:"limit_7d"`
		LimitMonthTotal *kimiRatioWindow `json:"limit_month_total"`
		LimitMonthCode  *kimiRatioWindow `json:"limit_month_code"`
	} `json:"usages"`
	Limits []kimiLimitItem    `json:"limits"`
	Usage  *kimiCounterDetail `json:"usage"`
}

func parseKimiAccountUsage(body []byte) (domain.AccountUsageSnapshot, error) {
	var raw kimiAccountUsageResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return domain.AccountUsageSnapshot{}, domain.NewAccountUsageError(domain.AccountUsageErrorInvalidResponse)
	}

	snapshot := domain.AccountUsageSnapshot{
		Ratios:   []domain.AccountUsageRatioMetric{},
		Counters: []domain.AccountUsageCounterMetric{},
	}
	ratioSpecs := []struct {
		id      string
		monthly bool
		window  *kimiRatioWindow
	}{
		{id: "window_5h", window: raw.Usages.Limit5h},
		{id: "window_7d", window: raw.Usages.Limit7d},
		{id: "month_total", monthly: true, window: raw.Usages.LimitMonthTotal},
		{id: "month_code", monthly: true, window: raw.Usages.LimitMonthCode},
	}
	has5h, has7d, hasMonthly := false, false, false
	for _, spec := range ratioSpecs {
		if spec.window == nil || !spec.window.UsedRatio.Valid {
			continue
		}
		usedRatio := math.Max(0, math.Min(1, spec.window.UsedRatio.Value))
		snapshot.Ratios = append(snapshot.Ratios, domain.AccountUsageRatioMetric{
			ID:        spec.id,
			UsedRatio: usedRatio,
			ResetAt:   spec.window.ResetTime.Value,
		})
		has5h = has5h || spec.id == "window_5h"
		has7d = has7d || spec.id == "window_7d"
		hasMonthly = hasMonthly || spec.monthly
	}

	for _, item := range raw.Limits {
		if counter, ok := normalizeKimiCounter("request_count", "requests", item.Detail); ok {
			if item.Window.Duration.Valid && item.Window.Duration.Value > 0 {
				counter.WindowDuration = item.Window.Duration.Value
			}
			counter.WindowTimeUnit = normalizeKimiTimeUnit(item.Window.TimeUnit)
			snapshot.Counters = append(snapshot.Counters, counter)
		}
	}
	// 老版 usage 与 7 天窗口表示同一额度，仅在缺少比例窗口时作为计数兜底。
	if len(snapshot.Ratios) == 0 && raw.Usage != nil {
		if counter, ok := normalizeKimiCounter("legacy_count", "count", *raw.Usage); ok {
			snapshot.Counters = append(snapshot.Counters, counter)
		}
	}

	switch {
	case !hasMonthly && has7d:
		snapshot.SummaryMetricID = "window_7d"
	case has5h:
		snapshot.SummaryMetricID = "window_5h"
	case has7d:
		snapshot.SummaryMetricID = "window_7d"
	case len(snapshot.Ratios) > 0:
		snapshot.SummaryMetricID = snapshot.Ratios[0].ID
	case len(snapshot.Counters) > 0:
		snapshot.SummaryMetricID = snapshot.Counters[0].ID
	}
	return snapshot, nil
}

func normalizeKimiCounter(id, unit string, detail kimiCounterDetail) (domain.AccountUsageCounterMetric, bool) {
	limit := nonNegativeKimiNumber(detail.Limit)
	used := nonNegativeKimiNumber(detail.Used)
	remaining := nonNegativeKimiNumber(detail.Remaining)
	if used == nil && limit != nil && remaining != nil {
		value := math.Max(0, *limit-*remaining)
		used = &value
	}
	if remaining == nil && limit != nil && used != nil {
		value := math.Max(0, *limit-*used)
		remaining = &value
	}
	if limit == nil || remaining == nil {
		return domain.AccountUsageCounterMetric{}, false
	}
	return domain.AccountUsageCounterMetric{
		ID:        id,
		Used:      used,
		Remaining: remaining,
		Limit:     limit,
		Unit:      unit,
		ResetAt:   detail.ResetTime.Value,
	}, true
}

func nonNegativeKimiNumber(number kimiFlexibleNumber) *float64 {
	if !number.Valid || number.Value < 0 {
		return nil
	}
	value := number.Value
	return &value
}

func normalizeKimiTimeUnit(unit string) string {
	return strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(unit)), "TIME_UNIT_")
}

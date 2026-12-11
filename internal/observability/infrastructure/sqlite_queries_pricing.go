package infrastructure

import (
	observabilitydomain "portico/internal/observability/domain"
)

// pricingAttentionLimit 限制设置页列出的模型数，按请求次数取最多的这些。
const pricingAttentionLimit = 50

// PricingAttentionModels 返回近 days 天里写入时未定价或按估算计价的模型，只计 token 数
// 大于 0 的请求，按请求次数倒序。尚未回填费用的旧行（has_pricing 为 NULL）不在其中。
func (q *SQLiteQueries) PricingAttentionModels(days int) ([]observabilitydomain.PricingAttentionModel, error) {
	if days <= 0 {
		days = RequestLogRetentionDays
	}
	db, err := q.readDB()
	if err != nil {
		return nil, err
	}
	since := utcBoundString(timeNow().AddDate(0, 0, -days))
	rows, err := db.Query(`SELECT COALESCE(model, '') AS model,
			CASE WHEN has_pricing = 0 THEN 'none' ELSE 'estimated' END AS kind,
			COALESCE(MAX(pricing_key), '') AS pricing_key,
			COUNT(*) AS requests,
			COALESCE(MAX(created_at), '') AS last_seen
		FROM request_log
		WHERE created_at >= ?
			AND (has_pricing = 0 OR pricing_kind = 'estimated')
			AND `+usageHasTokensSQL+`
		GROUP BY model, kind
		ORDER BY requests DESC, model
		LIMIT ?`, since, pricingAttentionLimit)
	if err != nil {
		if isNoSuchTableErr(err) {
			return []observabilitydomain.PricingAttentionModel{}, nil
		}
		return nil, err
	}
	defer rows.Close()
	result := make([]observabilitydomain.PricingAttentionModel, 0)
	for rows.Next() {
		var item observabilitydomain.PricingAttentionModel
		if err := rows.Scan(&item.Model, &item.Kind, &item.PricingKey, &item.Requests, &item.LastSeen); err != nil {
			return nil, err
		}
		if item.Model == "" {
			continue
		}
		if item.Kind == "none" {
			item.PricingKey = ""
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

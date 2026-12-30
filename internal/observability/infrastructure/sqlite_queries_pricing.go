package infrastructure

import (
	observabilitydomain "portico/internal/observability/domain"
)

const pricingAttentionLimit = 50

// PricingAttentionModels 按模型和写入时的计价种类统计未定价、估算请求，按次数倒序排列。
// 只计有 token 的请求，排除待回填的记录。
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

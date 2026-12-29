package infrastructure

import "strings"

const (
	requestLogHTTPStatusAll     = "all"
	requestLogHTTPStatusSuccess = "success"
	requestLogHTTPStatusFailed  = "failed"

	requestLogHTTPStatusSuccessCode = 200
)

// 空值和无效筛选条件默认只显示成功请求。
func normalizeRequestLogHTTPStatus(httpStatus string) string {
	switch strings.ToLower(strings.TrimSpace(httpStatus)) {
	case requestLogHTTPStatusAll:
		return requestLogHTTPStatusAll
	case requestLogHTTPStatusFailed:
		return requestLogHTTPStatusFailed
	default:
		return requestLogHTTPStatusSuccess
	}
}

func httpStatusSQLClause(httpStatus string) (string, []any) {
	switch httpStatus {
	case requestLogHTTPStatusSuccess:
		return " AND http_code = ?", []any{requestLogHTTPStatusSuccessCode}
	case requestLogHTTPStatusFailed:
		return " AND http_code >= ?", []any{400}
	default:
		return "", nil
	}
}

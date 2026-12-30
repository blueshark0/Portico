package storage

const (
	CoreDBName       = "default"
	RequestLogDBName = "request_log"
	// 统计和列表通过独立的只读池查询同一日志库，利用 WAL 与单连接写入并行。
	RequestLogReadDBName = "request_log_read"
	SessionDBName        = "session"
)

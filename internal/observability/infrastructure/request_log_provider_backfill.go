package infrastructure

import (
	"database/sql"
	"log"

	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"
)

const requestLogProviderBatchSize = 500

// ensureRequestLogProviderPendingIndex 让待回填队列的读取只与待回填行数成正比：
// 建索引时全表扫描一次，之后新写入总带 provider_id，不会再进入这个部分索引。
func ensureRequestLogProviderPendingIndex(db *sql.DB) error {
	requestLogWriteMu.Lock()
	defer requestLogWriteMu.Unlock()
	_, err := db.Exec("CREATE INDEX IF NOT EXISTS idx_request_log_provider_pending ON request_log(id) WHERE provider_id IS NULL")
	return err
}

// RunRequestLogProviderMaintenance 为升级前写入的日志回填供应商标识。耗时与历史行数
// 成正比，所以放在启动后的后台维护里，不阻塞窗口出现；中途退出下次启动继续。
// 回填完成前，这些旧行在按供应商筛选时暂时不可见，其余查询不受影响。
func RunRequestLogProviderMaintenance() error {
	db, err := storage.DB(storage.RequestLogDBName)
	if err != nil {
		return err
	}
	if err := ensureRequestLogProviderPendingIndex(db); err != nil {
		return err
	}
	return backfillRequestLogProviderIDs(db)
}

// backfillRequestLogProviderIDs 按 kernel.LegacyProviderID(平台, 名称快照) 换算旧行的标识：
// 旧版本禁止改名，名称就是旧数据的事实标识，换算结果与 app.db、session.db 的迁移一致。
// 名称对不上现存供应商的旧行也会得到标识，只是查不到对应供应商，筛选时显示为已删除。
// 名称为空的行写入空字符串，离开待回填队列。
func backfillRequestLogProviderIDs(db *sql.DB) error {
	var afterID int64
	total := 0
	for {
		updates, err := readRequestLogProviderBatch(db, afterID)
		if err != nil {
			return err
		}
		if len(updates) == 0 {
			break
		}
		if err := writeRequestLogProviderBatch(db, updates); err != nil {
			return err
		}
		afterID = updates[len(updates)-1].id
		total += len(updates)
	}
	if total > 0 {
		log.Printf("已为 %d 条历史 request_log 记录回填供应商标识\n", total)
	}
	return nil
}

type requestLogProviderUpdate struct {
	id         int64
	providerID kernel.ProviderID
}

func readRequestLogProviderBatch(db *sql.DB, afterID int64) ([]requestLogProviderUpdate, error) {
	rows, err := db.Query(`SELECT id, COALESCE(platform, ''), COALESCE(provider, '')
		FROM request_log WHERE provider_id IS NULL AND id > ? ORDER BY id LIMIT ?`, afterID, requestLogProviderBatchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	updates := make([]requestLogProviderUpdate, 0, requestLogProviderBatchSize)
	for rows.Next() {
		var id int64
		var platform, name string
		if err := rows.Scan(&id, &platform, &name); err != nil {
			return nil, err
		}
		update := requestLogProviderUpdate{id: id}
		if name != "" {
			update.providerID = kernel.LegacyProviderID(kernel.Platform(platform), name)
		}
		updates = append(updates, update)
	}
	return updates, rows.Err()
}

func writeRequestLogProviderBatch(db *sql.DB, updates []requestLogProviderUpdate) error {
	requestLogWriteMu.Lock()
	defer requestLogWriteMu.Unlock()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare("UPDATE request_log SET provider_id = ? WHERE id = ? AND provider_id IS NULL")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, update := range updates {
		if _, err := stmt.Exec(update.providerID.String(), update.id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	markRequestLogDataChanged()
	return nil
}

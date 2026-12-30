package infrastructure

import (
	"database/sql"
	"log"

	"portico/internal/shared/kernel"
	"portico/internal/shared/storage"
)

const requestLogProviderBatchSize = 500

// 部分索引只保留待回填的旧行，建好后无需反复扫描全表。
func ensureRequestLogProviderPendingIndex(db *sql.DB) error {
	requestLogWriteMu.Lock()
	defer requestLogWriteMu.Unlock()
	_, err := db.Exec("CREATE INDEX IF NOT EXISTS idx_request_log_provider_pending ON request_log(id) WHERE provider_id IS NULL")
	return err
}

// RunRequestLogProviderMaintenance 在后台分批回填供应商标识，中断后可在下次启动继续。
// 待回填的记录暂时不会出现在按供应商筛选的结果中。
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

// 旧版禁止改名，按平台和名称快照换算的标识须与配置和会话迁移一致。已删除的供应商也保留标识。
// 没有名称的行写入空串，区别于待回填的 NULL。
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

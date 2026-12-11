package infrastructure

import (
	"context"
	"database/sql"
	"strings"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/storage"
)

// CustomPriceStore 把用户自定义的模型价格存在 app.db（与供应商配置同库）。
// 模型名不区分大小写：同一模型改大小写再保存会覆盖原记录。
type CustomPriceStore struct {
	dbName string
}

func NewCustomPriceStore() *CustomPriceStore {
	return &CustomPriceStore{dbName: storage.CoreDBName}
}

// NewCustomPriceStoreOn 供测试使用独立的连接名。
func NewCustomPriceStoreOn(dbName string) *CustomPriceStore {
	return &CustomPriceStore{dbName: dbName}
}

func (s *CustomPriceStore) EnsureSchema() error {
	db, err := storage.DB(s.dbName)
	if err != nil {
		return err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS model_custom_prices (
		model TEXT PRIMARY KEY COLLATE NOCASE,
		input_per_mtok REAL NOT NULL DEFAULT 0,
		output_per_mtok REAL NOT NULL DEFAULT 0,
		cache_read_per_mtok REAL,
		cache_write_per_mtok REAL,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`)
	return err
}

func (s *CustomPriceStore) List(ctx context.Context) ([]observabilitydomain.CustomPrice, error) {
	db, err := storage.DB(s.dbName)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT model, input_per_mtok, output_per_mtok, cache_read_per_mtok, cache_write_per_mtok,
		COALESCE(updated_at, '') FROM model_custom_prices ORDER BY model COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prices := make([]observabilitydomain.CustomPrice, 0)
	for rows.Next() {
		var price observabilitydomain.CustomPrice
		var cacheRead, cacheWrite sql.NullFloat64
		if err := rows.Scan(&price.Model, &price.InputPerMTok, &price.OutputPerMTok, &cacheRead, &cacheWrite, &price.UpdatedAt); err != nil {
			return nil, err
		}
		price.CacheReadPerMTok = nullFloatPtr(cacheRead)
		price.CacheWritePerMTok = nullFloatPtr(cacheWrite)
		prices = append(prices, price)
	}
	return prices, rows.Err()
}

// Upsert 新增或覆盖一条自定义价格；模型名大小写以最后一次保存为准。
func (s *CustomPriceStore) Upsert(ctx context.Context, price observabilitydomain.CustomPrice) error {
	db, err := storage.DB(s.dbName)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO model_custom_prices
		(model, input_per_mtok, output_per_mtok, cache_read_per_mtok, cache_write_per_mtok, updated_at)
		VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(model) DO UPDATE SET
			model = excluded.model,
			input_per_mtok = excluded.input_per_mtok,
			output_per_mtok = excluded.output_per_mtok,
			cache_read_per_mtok = excluded.cache_read_per_mtok,
			cache_write_per_mtok = excluded.cache_write_per_mtok,
			updated_at = CURRENT_TIMESTAMP`,
		strings.TrimSpace(price.Model), price.InputPerMTok, price.OutputPerMTok,
		floatPtrValue(price.CacheReadPerMTok), floatPtrValue(price.CacheWritePerMTok))
	return err
}

func (s *CustomPriceStore) Delete(ctx context.Context, model string) error {
	db, err := storage.DB(s.dbName)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "DELETE FROM model_custom_prices WHERE model = ?", strings.TrimSpace(model))
	return err
}

func nullFloatPtr(value sql.NullFloat64) *float64 {
	if !value.Valid {
		return nil
	}
	v := value.Float64
	return &v
}

func floatPtrValue(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

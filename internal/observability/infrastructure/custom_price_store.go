package infrastructure

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/storage"
	mp "portico/resources/model-pricing"
)

// CustomPriceStore 与供应商配置共用数据库。SQLite 的 NOCASE 只忽略 ASCII 字母的大小写。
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
	if err != nil {
		return err
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS model_synced_overrides (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		entries TEXT NOT NULL DEFAULT '{}'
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

// Upsert 以最后一次保存的模型名大小写为准。
func (s *CustomPriceStore) Upsert(ctx context.Context, price observabilitydomain.CustomPrice) error {
	db, err := storage.DB(s.dbName)
	if err != nil {
		return err
	}
	return upsertPrice(ctx, db, price)
}

func upsertPrice(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, price observabilitydomain.CustomPrice) error {
	_, err := db.ExecContext(ctx, `INSERT INTO model_custom_prices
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

func (s *CustomPriceStore) SyncedOverrides(ctx context.Context) (map[string]mp.PricingEntry, error) {
	db, err := storage.DB(s.dbName)
	if err != nil {
		return nil, err
	}
	var overridesJSON []byte
	err = db.QueryRowContext(ctx, "SELECT entries FROM model_synced_overrides WHERE id = 1").Scan(&overridesJSON)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries map[string]mp.PricingEntry
	err = json.Unmarshal(overridesJSON, &entries)
	return entries, err
}

func ReplacePricesTx(ctx context.Context, tx *sql.Tx, prices []observabilitydomain.CustomPrice, overrides map[string]mp.PricingEntry) error {
	overridesJSON, err := json.Marshal(overrides)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO model_synced_overrides(id, entries) VALUES(1, ?)
		ON CONFLICT(id) DO UPDATE SET entries = excluded.entries`, string(overridesJSON)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM model_custom_prices"); err != nil {
		return err
	}
	for _, price := range prices {
		if err = upsertPrice(ctx, tx, price); err != nil {
			return err
		}
	}
	return nil
}

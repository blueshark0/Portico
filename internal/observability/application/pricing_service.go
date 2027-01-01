// Package application 处理模型价格的设置与查询。
package application

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"unicode"

	observabilitydomain "portico/internal/observability/domain"
	modelpricing "portico/resources/model-pricing"
)

// MaxPricePerMTok 是单项价格的上限（美元 / 百万 token），用来挡住多打几个零的误输入。
const MaxPricePerMTok = 10000

const maxModelNameLength = 200

var ErrInvalidCustomPrice = errors.New("自定义价格不合法")

type CustomPriceStore interface {
	SyncedOverrides(context.Context) (map[string]modelpricing.PricingEntry, error)
	List(ctx context.Context) ([]observabilitydomain.CustomPrice, error)
	Upsert(ctx context.Context, price observabilitydomain.CustomPrice) error
	Delete(ctx context.Context, model string) error
}

type PricingAttentionQueries interface {
	PricingAttentionModels(days int) ([]observabilitydomain.PricingAttentionModel, error)
}

type PricingTableRefresher interface {
	Info() *observabilitydomain.DownloadedPricingTable
	Refresh(ctx context.Context, proxyURL string) (*observabilitydomain.DownloadedPricingTable, error)
}

// PricingService 的价格变更立即用于后续计价，已写入的费用保持不变。
type PricingService struct {
	pricing *modelpricing.Service
	store   CustomPriceStore
	queries PricingAttentionQueries
	tables  PricingTableRefresher
	mu      sync.Mutex
}

func NewPricingService(pricing *modelpricing.Service, store CustomPriceStore, queries PricingAttentionQueries, tables PricingTableRefresher) *PricingService {
	return &PricingService{pricing: pricing, store: store, queries: queries, tables: tables}
}

// LoadCustomPrices 须在首次写入日志和回填费用前完成。
func (s *PricingService) LoadCustomPrices(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	overrides, err := s.store.SyncedOverrides(ctx)
	if err != nil {
		return err
	}
	prices, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	s.pricing.ReplaceUserPrices(customPrices(prices), overrides)
	return nil
}

func (s *PricingService) ListCustomPrices(ctx context.Context) ([]observabilitydomain.CustomPrice, error) {
	return s.store.List(ctx)
}

func (s *PricingService) SaveCustomPrice(ctx context.Context, price observabilitydomain.CustomPrice) (observabilitydomain.CustomPrice, error) {
	normalized, err := normalizeCustomPrice(price)
	if err != nil {
		return observabilitydomain.CustomPrice{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.Upsert(ctx, normalized); err != nil {
		return observabilitydomain.CustomPrice{}, err
	}
	if err := s.reloadLocked(ctx); err != nil {
		return observabilitydomain.CustomPrice{}, err
	}
	saved, err := s.store.List(ctx)
	if err != nil {
		return observabilitydomain.CustomPrice{}, err
	}
	for _, item := range saved {
		if strings.EqualFold(item.Model, normalized.Model) {
			return item, nil
		}
	}
	return normalized, nil
}

func (s *PricingService) DeleteCustomPrice(ctx context.Context, model string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return fmt.Errorf("%w：模型名不能为空", ErrInvalidCustomPrice)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.Delete(ctx, model); err != nil {
		return err
	}
	return s.reloadLocked(ctx)
}

// ListAttentionModels 同时返回模型写入时的计价方式和当前的匹配结果。
func (s *PricingService) ListAttentionModels(days int) ([]observabilitydomain.PricingAttentionModel, error) {
	items, err := s.queries.PricingAttentionModels(days)
	if err != nil {
		return nil, err
	}
	for i := range items {
		kind, key := s.pricing.Resolve(items[i].Model)
		items[i].CurrentKind, items[i].CurrentKey = string(kind), key
	}
	return items, nil
}

// SearchModels 在价格表里查找可参照的条目（不含自定义价格）。
func (s *PricingService) SearchModels(query string, limit int) []observabilitydomain.PricingCandidate {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	candidates := s.pricing.Search(query, limit)
	result := make([]observabilitydomain.PricingCandidate, 0, len(candidates))
	for _, c := range candidates {
		result = append(result, observabilitydomain.PricingCandidate{
			Key:               c.Key,
			Provider:          c.Provider,
			InputPerMTok:      perMTok(c.Entry.InputCostPerToken),
			OutputPerMTok:     perMTok(c.Entry.OutputCostPerToken),
			CacheReadPerMTok:  perMTok(c.Entry.CacheReadInputTokenCost),
			CacheWritePerMTok: perMTok(c.Entry.CacheCreationInputTokenCost),
		})
	}
	return result
}

func (s *PricingService) TableInfo() observabilitydomain.PricingTableInfo {
	builtin, _, override, custom := s.pricing.Counts()
	info := observabilitydomain.PricingTableInfo{BuiltinEntries: builtin, OverrideEntries: override, CustomPrices: custom}
	if s.tables != nil {
		info.Downloaded = s.tables.Info()
	}
	return info
}

// RefreshTable 更新失败时保留当前价格表，返回错误码供界面提示。
func (s *PricingService) RefreshTable(ctx context.Context, proxyURL string) observabilitydomain.PricingRefreshResult {
	if s.tables == nil {
		return observabilitydomain.PricingRefreshResult{Code: observabilitydomain.PricingRefreshWriteFailed, Message: "价格表更新不可用", Info: s.TableInfo()}
	}
	_, err := s.tables.Refresh(ctx, proxyURL)
	result := observabilitydomain.PricingRefreshResult{OK: err == nil, Info: s.TableInfo()}
	if err != nil {
		var refreshErr *observabilitydomain.PricingRefreshError
		if errors.As(err, &refreshErr) {
			result.Code, result.Message = refreshErr.Code, refreshErr.Detail
		} else {
			result.Code, result.Message = observabilitydomain.PricingRefreshNetwork, err.Error()
		}
	}
	return result
}

func (s *PricingService) reloadLocked(ctx context.Context) error {
	prices, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	s.pricing.SetCustomPrices(customPrices(prices))
	return nil
}

func customPrices(prices []observabilitydomain.CustomPrice) []modelpricing.CustomPrice {
	custom := make([]modelpricing.CustomPrice, 0, len(prices))
	for _, price := range prices {
		custom = append(custom, modelpricing.CustomPrice{
			Model:             price.Model,
			InputPerMTok:      price.InputPerMTok,
			OutputPerMTok:     price.OutputPerMTok,
			CacheReadPerMTok:  price.CacheReadPerMTok,
			CacheWritePerMTok: price.CacheWritePerMTok,
		})
	}
	return custom
}

func normalizeCustomPrice(price observabilitydomain.CustomPrice) (observabilitydomain.CustomPrice, error) {
	price.Model = strings.TrimSpace(price.Model)
	switch {
	case price.Model == "":
		return price, fmt.Errorf("%w：模型名不能为空", ErrInvalidCustomPrice)
	case len([]rune(price.Model)) > maxModelNameLength:
		return price, fmt.Errorf("%w：模型名过长", ErrInvalidCustomPrice)
	case strings.IndexFunc(price.Model, unicode.IsControl) >= 0:
		return price, fmt.Errorf("%w：模型名含有控制字符", ErrInvalidCustomPrice)
	}
	for _, value := range []*float64{&price.InputPerMTok, &price.OutputPerMTok, price.CacheReadPerMTok, price.CacheWritePerMTok} {
		if value == nil {
			continue
		}
		if math.IsNaN(*value) || math.IsInf(*value, 0) || *value < 0 || *value > MaxPricePerMTok {
			return price, fmt.Errorf("%w：价格须在 0 到 %d 之间", ErrInvalidCustomPrice, MaxPricePerMTok)
		}
	}
	price.UpdatedAt = ""
	return price, nil
}

func perMTok(perToken float64) float64 {
	// 换算为每百万 token 的美元单价后再四舍五入，避免显示浮点误差。
	return math.Round(perToken*1_000_000*1_000_000) / 1_000_000
}

func (s *PricingService) Overrides() map[string]modelpricing.PricingEntry {
	return s.pricing.Overrides()
}

func ValidatePrices(prices []observabilitydomain.CustomPrice) error {
	seen := map[string]bool{}
	for _, price := range prices {
		normalized, err := normalizeCustomPrice(price)
		if err != nil {
			return err
		}
		key := strings.ToLower(normalized.Model)
		if seen[key] || normalized.Model != price.Model {
			return ErrInvalidCustomPrice
		}
		seen[key] = true
	}
	return nil
}

func (s *PricingService) RestorePrices(prices []observabilitydomain.CustomPrice, overrides map[string]modelpricing.PricingEntry, commit func() error) error {
	if err := ValidatePrices(prices); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := commit(); err != nil {
		return err
	}
	s.pricing.ReplaceUserPrices(customPrices(prices), overrides)
	return nil
}

func (s *PricingService) IsLocalOverride(key string) bool {
	return s.pricing.IsLocalOverride(key)
}

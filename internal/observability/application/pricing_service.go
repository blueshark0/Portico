// Package application 承载观测上下文里带业务规则的用例：目前是模型价格的设置与查询。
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

// ErrInvalidCustomPrice 表示自定义价格不合法；界面会先做同样的校验，这里是兜底。
var ErrInvalidCustomPrice = errors.New("自定义价格不合法")

// CustomPriceStore 是自定义价格的持久化。
type CustomPriceStore interface {
	List(ctx context.Context) ([]observabilitydomain.CustomPrice, error)
	Upsert(ctx context.Context, price observabilitydomain.CustomPrice) error
	Delete(ctx context.Context, model string) error
}

// PricingAttentionQueries 列出写入时未定价或估算的模型。
type PricingAttentionQueries interface {
	PricingAttentionModels(days int) ([]observabilitydomain.PricingAttentionModel, error)
}

// PricingTableRefresher 管理手动更新的价格表（下载层）。
type PricingTableRefresher interface {
	Info() *observabilitydomain.DownloadedPricingTable
	Refresh(ctx context.Context, proxyURL string) (*observabilitydomain.DownloadedPricingTable, error)
}

// PricingService 管理自定义价格，并把它们装进写入时计价用的定价服务：
// 保存或删除后立即生效，只影响之后写入的请求。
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

// LoadCustomPrices 把库里的自定义价格装进定价服务。启动时在 relay 写入日志与成本回填之前调用。
func (s *PricingService) LoadCustomPrices(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked(ctx)
}

func (s *PricingService) ListCustomPrices(ctx context.Context) ([]observabilitydomain.CustomPrice, error) {
	return s.store.List(ctx)
}

// SaveCustomPrice 校验并保存一条自定义价格，随即生效。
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

// DeleteCustomPrice 删除一条自定义价格，之后的新请求回到价格表计价。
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

// ListAttentionModels 列出近 days 天写入时未定价或估算的模型，并附上现在的新请求会用的计价方式。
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

// TableInfo 返回当前价格来源与条目数。
func (s *PricingService) TableInfo() observabilitydomain.PricingTableInfo {
	builtin, _, override, custom := s.pricing.Counts()
	info := observabilitydomain.PricingTableInfo{BuiltinEntries: builtin, OverrideEntries: override, CustomPrices: custom}
	if s.tables != nil {
		info.Downloaded = s.tables.Info()
	}
	return info
}

// RefreshTable 手动更新价格表。失败时保留原价格表，结果里带上原因代码供界面提示；
// 新价格只影响之后写入的请求。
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
	s.pricing.SetCustomPrices(custom)
	return nil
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
	// 价格表以美元 / token 记，换算后四舍五入到 1e-6 美元，避免 0.30000000000000004 这类显示。
	return math.Round(perToken*1_000_000*1_000_000) / 1_000_000
}

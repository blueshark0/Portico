package infrastructure

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/storage"
	modelpricing "portico/resources/model-pricing"
)

// 优先使用镜像，减少国内网络访问 GitHub 原站失败的影响。
var defaultPricingTableSources = []string{
	"https://cdn.jsdelivr.net/gh/BerriAI/litellm@main/model_prices_and_context_window.json",
	"https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json",
}

const (
	pricingTableDirName        = "model-pricing"
	pricingTableFileName       = "litellm.json"
	pricingTableMetaFileName   = "litellm.meta.json"
	pricingTableMaxBytes       = 32 << 20
	pricingTableMinEntries     = 1000
	pricingTableHeaderTimeout  = 20 * time.Second
	pricingTableRequestTimeout = 60 * time.Second
	pricingTableTotalTimeout   = 2 * time.Minute
	pricingTableMaxRedirects   = 5
)

type pricingTableMeta struct {
	FetchedAt     string `json:"fetched_at"`
	SourceURL     string `json:"source_url"`
	SHA256        string `json:"sha256"`
	Entries       int    `json:"entries"`
	BuiltinSHA256 string `json:"builtin_sha256"`
}

// PricingTableManager 单独保存下载的 LiteLLM 价格表，避免改写用户的覆盖文件。
type PricingTableManager struct {
	pricing   *modelpricing.Service
	dir       string
	sources   []string
	newClient func(proxyURL string) (*http.Client, error)
	now       func() time.Time
	// 测试可调低下载大小和最少条目数的限制。
	maxBytes   int64
	minEntries int

	refreshing atomic.Bool
	mu         sync.Mutex
	meta       *pricingTableMeta
	stale      bool
}

func NewPricingTableManager(pricing *modelpricing.Service) *PricingTableManager {
	dir, err := storage.AppDataPath(pricingTableDirName)
	if err != nil {
		log.Printf("[model-pricing] 无法定位价格表目录: %v\n", err)
	}
	return newPricingTableManager(pricing, dir, defaultPricingTableSources, newPricingHTTPClient)
}

func newPricingTableManager(pricing *modelpricing.Service, dir string, sources []string, newClient func(string) (*http.Client, error)) *PricingTableManager {
	return &PricingTableManager{
		pricing:    pricing,
		dir:        dir,
		sources:    sources,
		newClient:  newClient,
		now:        time.Now,
		maxBytes:   pricingTableMaxBytes,
		minEntries: pricingTableMinEntries,
	}
}

// Load 在内置表变更后将旧下载表标为过期，等待重新下载。
// 缺少元数据视为无下载记录。价格表读取、校验或解析失败时返回错误。
func (m *PricingTableManager) Load() error {
	if m == nil || m.dir == "" || m.pricing == nil {
		return nil
	}
	metaData, err := os.ReadFile(filepath.Join(m.dir, pricingTableMetaFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var meta pricingTableMeta
	if err := json.Unmarshal(metaData, &meta); err != nil {
		return fmt.Errorf("解析价格表元数据失败: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if meta.BuiltinSHA256 != modelpricing.BuiltinFingerprint() {
		m.meta, m.stale = &meta, true
		return nil
	}
	data, err := os.ReadFile(filepath.Join(m.dir, pricingTableFileName))
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != meta.SHA256 {
		return errors.New("下载的价格表与元数据记录的校验和不符，已忽略")
	}
	table, err := modelpricing.ParseTable(data)
	if err != nil {
		return fmt.Errorf("解析下载的价格表失败: %w", err)
	}
	m.pricing.ReplaceDownloaded(table)
	m.meta, m.stale = &meta, false
	return nil
}

// Info 在尚未载入或保存下载表元数据时返回 nil。
func (m *PricingTableManager) Info() *observabilitydomain.DownloadedPricingTable {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.meta == nil {
		return nil
	}
	return &observabilitydomain.DownloadedPricingTable{
		Entries:   m.meta.Entries,
		FetchedAt: m.meta.FetchedAt,
		SourceURL: m.meta.SourceURL,
		Stale:     m.stale,
	}
}

// Refresh 同时只允许一次更新。价格表和元数据都写入成功后才替换内存中的表。
// 失败时保留当前生效的价格表，并返回带原因代码的错误。
func (m *PricingTableManager) Refresh(ctx context.Context, proxyURL string) (*observabilitydomain.DownloadedPricingTable, error) {
	if !m.refreshing.CompareAndSwap(false, true) {
		return nil, &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshInProgress}
	}
	defer m.refreshing.Store(false)
	if m.dir == "" {
		return nil, &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshWriteFailed, Detail: "无法定位数据目录"}
	}

	ctx, cancel := context.WithTimeout(ctx, pricingTableTotalTimeout)
	defer cancel()
	client, err := m.newClient(proxyURL)
	if err != nil {
		return nil, &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshProxy, Detail: err.Error()}
	}
	data, source, err := m.download(ctx, client)
	if err != nil {
		return nil, err
	}
	table, err := modelpricing.ParseTable(data)
	if err != nil {
		return nil, &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshInvalid, Detail: err.Error()}
	}
	if table.Len() < m.minEntries {
		return nil, &observabilitydomain.PricingRefreshError{
			Code:   observabilitydomain.PricingRefreshInvalid,
			Detail: fmt.Sprintf("只有 %d 个可用条目", table.Len()),
		}
	}

	sum := sha256.Sum256(data)
	meta := pricingTableMeta{
		FetchedAt:     m.now().UTC().Format(timeLayout),
		SourceURL:     source,
		SHA256:        hex.EncodeToString(sum[:]),
		Entries:       table.Len(),
		BuiltinSHA256: modelpricing.BuiltinFingerprint(),
	}
	if err := m.save(data, meta); err != nil {
		return nil, &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshWriteFailed, Detail: err.Error()}
	}
	m.mu.Lock()
	m.pricing.ReplaceDownloaded(table)
	m.meta, m.stale = &meta, false
	m.mu.Unlock()
	return m.Info(), nil
}

func (m *PricingTableManager) download(ctx context.Context, client *http.Client) ([]byte, string, error) {
	var lastErr error
	for _, source := range m.sources {
		data, err := fetchPricingTable(ctx, client, source, m.maxBytes)
		if err == nil {
			return data, source, nil
		}
		log.Printf("[model-pricing] 从 %s 下载价格表失败: %v\n", source, err)
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	if lastErr == nil {
		lastErr = &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshNetwork, Detail: "没有可用的下载来源"}
	}
	return nil, "", lastErr
}

func fetchPricingTable(ctx context.Context, client *http.Client, source string, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, pricingTableRequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshNetwork, Detail: err.Error()}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, classifyFetchError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshHTTPStatus, Detail: resp.Status}
	}
	if resp.ContentLength > maxBytes {
		return nil, &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshTooLarge, Detail: fmt.Sprintf("%d 字节", resp.ContentLength)}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, classifyFetchError(err)
	}
	if int64(len(data)) > maxBytes {
		return nil, &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshTooLarge, Detail: fmt.Sprintf("超过 %d 字节", maxBytes)}
	}
	return data, nil
}

func classifyFetchError(err error) error {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshTimeout, Detail: err.Error()}
	}
	return &observabilitydomain.PricingRefreshError{Code: observabilitydomain.PricingRefreshNetwork, Detail: err.Error()}
}

// 先写价格表，再写元数据。启动时缺少元数据或校验和不符都会阻止加载。
func (m *PricingTableManager) save(data []byte, meta pricingTableMeta) error {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	if err := storage.AtomicWriteFile(filepath.Join(m.dir, pricingTableFileName), data, 0o644); err != nil {
		return err
	}
	metaData, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return storage.AtomicWriteFile(filepath.Join(m.dir, pricingTableMetaFileName), metaData, 0o644)
}

// 未配置全局代理时沿用环境变量中的代理。重定向只允许跳到 HTTPS。
func newPricingHTTPClient(proxyURL string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = pricingTableHeaderTimeout
	if proxyURL = strings.TrimSpace(proxyURL); proxyURL != "" {
		parsed, err := url.Parse(proxyURL)
		if err != nil {
			return nil, fmt.Errorf("代理地址无效: %w", err)
		}
		switch parsed.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			return nil, fmt.Errorf("不支持的代理协议: %s", parsed.Scheme)
		}
		if parsed.Host == "" {
			return nil, errors.New("代理地址缺少主机名")
		}
		transport.Proxy = http.ProxyURL(parsed)
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return fmt.Errorf("拒绝跳转到非 HTTPS 地址: %s", req.URL.Redacted())
			}
			if len(via) >= pricingTableMaxRedirects {
				return errors.New("重定向次数过多")
			}
			return nil
		},
	}, nil
}

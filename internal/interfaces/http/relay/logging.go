package relay

import (
	"bytes"
	"log"
	"os"
	"strings"
	"time"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/kernel"
)

// 限制单条错误日志的大小，避免 HTML 错误页占满日志回扫窗口。
const maxUpstreamErrorBodyBytes = 8 * 1024

var relayDebugEnabled = os.Getenv("PORTICO_DEBUG_RELAY") == "1"

func relayDebugf(format string, args ...any) {
	if !relayDebugEnabled {
		return
	}
	log.Printf(format, args...)
}

func relayWarnf(format string, args ...any) {
	log.Printf("[WARN] [relay] "+format, args...)
}

type upstreamErrorCollector struct {
	buf       bytes.Buffer
	truncated bool
}

func (c *upstreamErrorCollector) hook(data []byte) (bool, []byte) {
	if remaining := maxUpstreamErrorBodyBytes - c.buf.Len(); remaining > 0 {
		if len(data) > remaining {
			c.buf.Write(data[:remaining])
			c.truncated = true
		} else {
			c.buf.Write(data)
		}
	} else if len(data) > 0 {
		c.truncated = true
	}
	return true, data
}

func (c *upstreamErrorCollector) logWith(providerName, model string, status int) {
	body := strings.TrimSpace(c.buf.String())
	if body == "" {
		relayWarnf("上游错误响应: provider=%s model=%s status=%d (无响应体)", providerName, model, status)
		return
	}
	if c.truncated {
		body += "...(已截断)"
	}
	relayWarnf("上游错误响应: provider=%s model=%s status=%d body=%s", providerName, model, status, body)
}

func (s *Server) startRequestLogRetentionTask() {
	if s == nil || s.retentionCleanup == nil {
		return
	}
	s.backgroundWG.Add(1)
	go func() {
		defer s.backgroundWG.Done()
		ticker := time.NewTicker(requestLogCleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := s.retentionCleanup(); err != nil {
					log.Printf("定时清理 request_log 失败: %v\n", err)
				}
			case <-s.shutdownCh:
				return
			}
		}
	}()
}

func (s *Server) stopBackgroundWorkers() {
	if s == nil {
		return
	}
	s.shutdownOnce.Do(func() {
		close(s.shutdownCh)
	})
	if s.requestLogWorker != nil {
		s.requestLogWorker.Stop()
	}
	if s.sessionUpdateWorker != nil {
		s.sessionUpdateWorker.Stop()
	}
	s.backgroundWG.Wait()
}

func (s *Server) enqueueRequestLog(logEntry *observabilitydomain.RequestLog) {
	if s == nil || logEntry == nil {
		return
	}
	if logEntry.CreatedAt == "" {
		// 按请求完成时间统计，避免批量写入延迟把请求划到下一个统计区间。
		logEntry.CreatedAt = time.Now().UTC().Format(time.DateTime)
	}
	if s.requestLogWorker == nil {
		s.writeRequestLogSync(logEntry)
		return
	}
	s.requestLogWorker.Enqueue(logEntry)
}

func (s *Server) writeRequestLogSync(logEntry *observabilitydomain.RequestLog) {
	if logEntry == nil || s.requestLogSink == nil {
		return
	}
	if err := s.requestLogSink.ProcessSingle(logEntry); err != nil {
		log.Printf("写入 request_log 失败: %v\n", err)
	}
}

func (s *Server) requestLogHook(platform kernel.Platform, usage *observabilitydomain.RequestLog) func(data []byte) (bool, []byte) {
	var parser TokenUsageParser
	if s.tokenParserFor != nil {
		parser = s.tokenParserFor(platform)
	}
	return func(data []byte) (bool, []byte) {
		payload := strings.TrimSpace(string(data))
		parseEventPayload(payload, parser, usage)
		return true, data
	}
}

func parseEventPayload(payload string, parser TokenUsageParser, usage *observabilitydomain.RequestLog) {
	if parser == nil || usage == nil || payload == "" {
		return
	}
	foundData := false
	lines := strings.Split(payload, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			foundData = true
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" {
				continue
			}
			parser.Parse(data, usage)
		}
	}
	// 非流式响应用整个 JSON 对象解析用量。
	if !foundData && strings.HasPrefix(strings.TrimSpace(payload), "{") {
		parser.Parse(payload, usage)
	}
}

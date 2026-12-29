package relay

import (
	"bytes"
	"sync"
	"time"

	observabilitydomain "portico/internal/observability/domain"
)

// 首 token 耗时按首条非空 SSE 数据行或收到的 JSON 对象计，零表示没有样本。
func withFirstTokenTiming(start time.Time, usage *observabilitydomain.RequestLog, next func([]byte) (bool, []byte)) func([]byte) (bool, []byte) {
	if next == nil {
		next = func(data []byte) (bool, []byte) { return true, data }
	}
	var once sync.Once
	return func(data []byte) (bool, []byte) {
		if usage != nil && hasResponseDataEvent(data) {
			once.Do(func() {
				usage.TTFTSec = time.Since(start).Seconds()
			})
		}
		return next(data)
	}
}

func hasResponseDataEvent(data []byte) bool {
	payload := bytes.TrimSpace(data)
	if len(payload) == 0 {
		return false
	}
	foundData := false
	for _, line := range bytes.Split(payload, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		foundData = true
		if len(bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))) > 0 {
			return true
		}
	}
	return !foundData && bytes.HasPrefix(payload, []byte("{"))
}

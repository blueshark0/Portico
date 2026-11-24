package relay

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

type codexStreamStatus uint8

const (
	codexStreamPending codexStreamStatus = iota
	codexStreamCompleted
	codexStreamFailed
)

// codexStreamOutcome 跟踪 Responses SSE 的业务终止事件。HTTP 200 只表示
// 流已建立；真正的成功或失败由 response.completed / response.failed /
// response.incomplete 决定。
type codexStreamOutcome struct {
	status    codexStreamStatus
	eventType string
}

func (o *codexStreamOutcome) Observe(payload []byte) {
	if o == nil || o.status != codexStreamPending || len(payload) == 0 {
		return
	}
	for _, line := range strings.Split(string(payload), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		eventType := gjson.Get(data, "type").String()
		switch eventType {
		case "response.completed":
			response := gjson.Get(data, "response")
			if response.Get("status").String() != "completed" ||
				!missingOrNull(response.Get("error")) ||
				!missingOrNull(response.Get("incomplete_details")) {
				continue
			}
			o.status = codexStreamCompleted
			o.eventType = eventType
			return
		case "response.failed", "response.incomplete":
			o.status = codexStreamFailed
			o.eventType = eventType
			return
		}
	}
}

func (o *codexStreamOutcome) Status() codexStreamStatus {
	if o == nil {
		return codexStreamPending
	}
	return o.status
}

func (o *codexStreamOutcome) EventType() string {
	if o == nil {
		return ""
	}
	return o.eventType
}

// result 结合流拷贝结果给出本次请求的成败。还没出现终止事件时，回落到
// 传输层结果。
func (o *codexStreamOutcome) result(copyErr error) (bool, error) {
	switch o.Status() {
	case codexStreamCompleted:
		// Codex 把 response.completed 当作业务终点，可能在收到该事件后
		// 立即关闭下游连接，不再等待 HTTP chunked 的 0 chunk。此时
		// 上游读取会因请求 context 传播返回 context.Canceled，但供应商
		// 已经成功服务本次会话，仍应绑定或续期。
		if copyErr == nil {
			return true, nil
		}
		if errors.Is(copyErr, context.Canceled) {
			relayDebugf("Codex 已完成，忽略流收尾取消: %v", copyErr)
			return true, nil
		}
		return false, copyErr
	case codexStreamFailed:
		if copyErr != nil {
			return false, copyErr
		}
		return false, fmt.Errorf("upstream codex stream ended with %s", o.EventType())
	}
	return copyErr == nil, copyErr
}

func missingOrNull(result gjson.Result) bool {
	return !result.Exists() || result.Type == gjson.Null
}

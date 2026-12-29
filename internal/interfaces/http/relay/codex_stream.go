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

// HTTP 200 只表示流已建立。Codex 以首个有效的终止事件判断业务结果。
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

// 未收到有效的终止事件时，以传输结果为准。
func (o *codexStreamOutcome) result(copyErr error) (bool, error) {
	switch o.Status() {
	case codexStreamCompleted:
		// Codex 收到完成事件后可能在 HTTP 分块传输结束前断开连接。
		// 由此传到上游的取消信号不应阻止本次成功请求建立会话绑定。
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

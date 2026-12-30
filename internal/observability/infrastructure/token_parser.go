package infrastructure

import (
	"strings"

	observabilitydomain "portico/internal/observability/domain"
	"portico/internal/shared/kernel"

	"github.com/tidwall/gjson"
)

type TokenUsageParser interface {
	Parse(data string, usage *observabilitydomain.RequestLog)
}

func GetTokenParser(platform kernel.Platform) TokenUsageParser {
	switch platform {
	case kernel.PlatformCodex:
		return &CodexTokenParser{}
	case kernel.PlatformGemini:
		return &GeminiTokenParser{}
	default:
		return &ClaudeTokenParser{}
	}
}

// Claude 的初始用量和后续累计值可能包含相同的 token。只覆盖事件中出现的字段，避免重复计数。
func applyTokenField(data, path string, target *int) {
	if result := gjson.Get(data, path); result.Exists() {
		*target = int(result.Int())
	}
}

// 嵌套响应模型优先于顶层兼容字段。空值和无效字段不能清除已采集的模型。
func applyResponseModel(data string, usage *observabilitydomain.RequestLog, paths ...string) {
	for _, path := range paths {
		result := gjson.Get(data, path)
		if result.Type != gjson.String {
			continue
		}
		if model := strings.TrimSpace(result.String()); model != "" {
			usage.ResponseModel = model
		}
	}
}

type ClaudeTokenParser struct{}

// Parse 处理三种输入：message_start 事件（message.usage.* 初始值）、
// message_delta 事件（顶层 usage.* 累计值）、非流式响应（顶层 usage.*）。
func (p *ClaudeTokenParser) Parse(data string, usage *observabilitydomain.RequestLog) {
	applyResponseModel(data, usage, "model", "message.model")
	applyTokenField(data, "message.usage.input_tokens", &usage.InputTokens)
	applyTokenField(data, "message.usage.output_tokens", &usage.OutputTokens)
	applyTokenField(data, "message.usage.cache_creation_input_tokens", &usage.CacheCreateTokens)
	applyTokenField(data, "message.usage.cache_read_input_tokens", &usage.CacheReadTokens)
	applyTokenField(data, "usage.input_tokens", &usage.InputTokens)
	applyTokenField(data, "usage.output_tokens", &usage.OutputTokens)
	applyTokenField(data, "usage.cache_creation_input_tokens", &usage.CacheCreateTokens)
	applyTokenField(data, "usage.cache_read_input_tokens", &usage.CacheReadTokens)
}

type CodexTokenParser struct{}

// Parse 处理 SSE 的 response.completed 事件（response.usage）与非流式响应（顶层 usage）。
func (p *CodexTokenParser) Parse(data string, usage *observabilitydomain.RequestLog) {
	applyResponseModel(data, usage, "model", "response.model")
	p.applyUsage(gjson.Get(data, "response.usage"), usage)
	p.applyUsage(gjson.Get(data, "usage"), usage)
}

func (p *CodexTokenParser) applyUsage(node gjson.Result, usage *observabilitydomain.RequestLog) {
	if !node.Exists() {
		return
	}
	totalInput := int(node.Get("input_tokens").Int())
	cachedInput := int(node.Get("input_tokens_details.cached_tokens").Int())
	nonCachedInput := totalInput - cachedInput
	if nonCachedInput < 0 {
		nonCachedInput = 0
	}
	usage.InputTokens = nonCachedInput
	usage.OutputTokens = int(node.Get("output_tokens").Int())
	usage.CacheReadTokens = cachedInput
	usage.ReasoningTokens = int(node.Get("output_tokens_details.reasoning_tokens").Int())
}

type GeminiTokenParser struct{}

// Parse 只更新 Gemini 流中当前块提供的用量字段。输入量可能重复，候选输出量是累计值，不能逐块相加。
func (p *GeminiTokenParser) Parse(data string, usage *observabilitydomain.RequestLog) {
	meta := gjson.Get(data, "usageMetadata")
	if !meta.Exists() {
		return
	}
	if v := meta.Get("promptTokenCount"); v.Exists() {
		usage.InputTokens = int(v.Int())
	}
	if v := meta.Get("candidatesTokenCount"); v.Exists() {
		usage.OutputTokens = int(v.Int())
	}
	if v := meta.Get("cachedContentTokenCount"); v.Exists() {
		usage.CacheReadTokens = int(v.Int())
	}
	// 总量还包含思考 token，超出输入和候选输出的部分也计入输出。
	if total := meta.Get("totalTokenCount").Int(); total > 0 {
		remaining := int(total) - usage.InputTokens
		if remaining > usage.OutputTokens {
			usage.OutputTokens = remaining
		}
	}
}

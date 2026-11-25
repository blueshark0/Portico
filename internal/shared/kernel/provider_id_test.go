package kernel

import (
	"regexp"
	"testing"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func TestNewProviderIDIsRandomUUID(t *testing.T) {
	seen := make(map[ProviderID]struct{})
	for range 64 {
		id := NewProviderID()
		if !uuidPattern.MatchString(id.String()) {
			t.Fatalf("NewProviderID() = %q, want UUID", id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("NewProviderID() repeated %q", id)
		}
		seen[id] = struct{}{}
	}
}

// 这些向量把换算结果钉死：已升级设备的存量数据、v1 云端快照与旧 JSON 配置
// 都依赖同一结果，任何改动都会让跨库、跨设备的引用断开。
func TestLegacyProviderIDIsPinned(t *testing.T) {
	cases := []struct {
		platform Platform
		name     string
		want     ProviderID
	}{
		// 期望值已用 Python uuid.uuid5 独立核对。
		{PlatformClaude, "Anthropic", "21cfa4dd-0005-509e-9eba-69316c9e1238"},
		{PlatformCodex, "Anthropic", "135a33fe-0dab-56c5-9ea2-f9712e1e8ee4"},
		{PlatformGemini, "Kimi Coding", "2b5d0fbe-94bc-586d-a096-a8ece160cefb"},
	}
	for _, tc := range cases {
		got := LegacyProviderID(tc.platform, tc.name)
		if got != tc.want {
			t.Errorf("LegacyProviderID(%s, %q) = %q, want %q", tc.platform, tc.name, got, tc.want)
		}
	}
}

func TestLegacyProviderIDSeparatesPlatformAndName(t *testing.T) {
	if LegacyProviderID(PlatformClaude, "a") == LegacyProviderID(PlatformCodex, "a") {
		t.Fatal("同名供应商在不同平台必须得到不同标识")
	}
	if LegacyProviderID(PlatformClaude, "a") == LegacyProviderID(PlatformClaude, "A") {
		t.Fatal("旧数据按名称精确匹配，大小写不同必须得到不同标识")
	}
	if LegacyProviderID(PlatformClaude, "a") != LegacyProviderID(PlatformClaude, "a") {
		t.Fatal("换算必须确定")
	}
}

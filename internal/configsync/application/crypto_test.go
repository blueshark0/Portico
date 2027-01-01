package application

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configsyncdomain "portico/internal/configsync/domain"
	routingdomain "portico/internal/routing/domain"
	"portico/internal/shared/kernel"
)

func sampleSnapshot() configsyncdomain.ConfigSnapshot {
	defaultID := kernel.ProviderID("6b0f6c1e-2c7a-4e0b-9a51-3f2d8c7e4a10")
	return configsyncdomain.ConfigSnapshot{
		Backend: configsyncdomain.BackendSnapshot{
			AppPreferences: routingdomain.AppPreferences{
				ShowHeatmap:   true,
				ShowHomeTitle: true,
				ProxyEnabled:  true,
				ProxyURL:      "http://127.0.0.1:7890",
			},
			ClaudeProfile: routingdomain.RouteProfile{
				Platform:          kernel.PlatformClaude,
				DefaultProviderID: &defaultID,
				Providers: []routingdomain.Provider{{
					ID:              defaultID,
					Name:            "alpha",
					APIURL:          "https://api.example.com",
					APIKey:          "sk-alpha",
					OfficialSite:    "https://example.com",
					Tint:            "rgba(0,0,0,0.1)",
					Accent:          "#0a84ff",
					Position:        1,
					SupportedModels: map[string]bool{"claude-sonnet-4": true},
					ModelMapping:    map[string]string{"claude-*": "vendor/claude-*"},
					RequestBodyReplacements: []routingdomain.RequestBodyReplacement{
						{Path: "metadata.user_id", Value: "fixed"},
					},
					ProxyMode:          "custom",
					ProxyURL:           "socks5://127.0.0.1:1080",
					InsecureSkipVerify: true,
				}},
			},
			CodexProfile:  routingdomain.RouteProfile{Platform: kernel.PlatformCodex, Providers: []routingdomain.Provider{}},
			GeminiProfile: routingdomain.RouteProfile{Platform: kernel.PlatformGemini, Providers: []routingdomain.Provider{}},
		},
		UI: configsyncdomain.UIPreferences{Theme: "dark", Locale: "zh"},
	}
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	snapshot := sampleSnapshot()
	now := time.Date(2026, 7, 7, 10, 0, 0, 0, time.UTC)

	payload, meta, err := EncryptSnapshot(snapshot, "correct horse", "device-a", "1.0.0", now)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if meta.UpdatedAt != "2026-07-07T10:00:00Z" || meta.DeviceName != "device-a" || meta.SchemaVersion != configsyncdomain.SchemaVersion {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	decrypted, decMeta, err := DecryptSnapshot(payload, "correct horse")
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if decMeta.UpdatedAt != meta.UpdatedAt || decMeta.AppVersion != "1.0.0" {
		t.Fatalf("unexpected decrypted meta: %+v", decMeta)
	}

	original, _ := json.Marshal(snapshot)
	restored, _ := json.Marshal(decrypted)
	if string(original) != string(restored) {
		t.Fatalf("round-trip mismatch:\n original: %s\n restored: %s", original, restored)
	}
}

func TestEncryptDecryptRoundTripAPIKeys(t *testing.T) {
	snapshot := sampleSnapshot()
	provider := &snapshot.Backend.ClaudeProfile.Providers[0]
	provider.APIKeys = []routingdomain.ProviderAPIKey{
		{ID: "daily", Value: "sk-daily", Note: "Daily use"},
		{ID: "backup", Value: "sk-backup", Note: "Backup"},
	}
	provider.ActiveAPIKeyID = "backup"
	provider.APIKey = "sk-backup"

	payload, _, err := EncryptSnapshot(snapshot, "correct horse", "device-a", "1.0.0", time.Now())
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	decrypted, _, err := DecryptSnapshot(payload, "correct horse")
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	got := decrypted.Backend.ClaudeProfile.Providers[0]
	if len(got.APIKeys) != 2 || got.APIKeys[0] != provider.APIKeys[0] || got.APIKeys[1] != provider.APIKeys[1] ||
		got.ActiveAPIKeyID != "backup" || got.APIKey != "sk-backup" || got.EffectiveAPIKey() != "sk-backup" {
		t.Fatalf("API keys lost in snapshot round trip: %+v", got)
	}
}

func TestDecryptSnapshotRejectsWrongPassphrase(t *testing.T) {
	payload, _, err := EncryptSnapshot(sampleSnapshot(), "correct horse", "device-a", "1.0.0", time.Now())
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if _, _, err := DecryptSnapshot(payload, "wrong passphrase"); err == nil {
		t.Fatal("expected wrong passphrase to fail decryption")
	}
}

func TestDecryptSnapshotRejectsTamperedCiphertext(t *testing.T) {
	payload, _, err := EncryptSnapshot(sampleSnapshot(), "correct horse", "device-a", "1.0.0", time.Now())
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(payload, &envelope); err != nil {
		t.Fatalf("parse envelope: %v", err)
	}
	raw, _ := base64.StdEncoding.DecodeString(envelope["ciphertext"].(string))
	raw[0] ^= 0xff
	envelope["ciphertext"] = base64.StdEncoding.EncodeToString(raw)
	tampered, _ := json.Marshal(envelope)

	if _, _, err := DecryptSnapshot(tampered, "correct horse"); err == nil {
		t.Fatal("expected tampered ciphertext to fail authentication")
	}
}

func TestDecryptSnapshotRejectsGarbage(t *testing.T) {
	if _, _, err := DecryptSnapshot([]byte("not json at all"), "pass"); err == nil {
		t.Fatal("expected garbage payload to be rejected")
	}
	if _, _, err := DecryptSnapshot([]byte(`{"schemaVersion":0}`), "pass"); err == nil {
		t.Fatal("expected incomplete envelope to be rejected")
	}
}

func TestEncryptSnapshotRequiresPassphrase(t *testing.T) {
	if _, _, err := EncryptSnapshot(sampleSnapshot(), "   ", "device", "1.0.0", time.Now()); err == nil {
		t.Fatal("expected blank passphrase to be rejected")
	}
}

func TestReadEnvelopeMeta(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	payload, _, err := EncryptSnapshot(sampleSnapshot(), "pass", "laptop", "0.9.9", now)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	meta, err := ReadEnvelopeMeta(payload)
	if err != nil {
		t.Fatalf("read meta: %v", err)
	}
	if !meta.Exists || meta.DeviceName != "laptop" || meta.AppVersion != "0.9.9" || meta.UpdatedAt != "2026-01-02T03:04:05Z" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
}

// v2 快照直接序列化路由模型。字段或 JSON 标签变化时需检查跨设备兼容性，
// 不兼容的改动需要升级格式版本并保留旧版解码器。
func TestSnapshotV2WireFormatIsStable(t *testing.T) {
	got, err := json.Marshal(sampleSnapshot())
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	want := strings.Join([]string{
		`{"backend":{"appPreferences":{"show_heatmap":true,"show_home_title":true,"proxy_enabled":true,"proxy_url":"http://127.0.0.1:7890"},`,
		`"claudeProfile":{"platform":"claude","defaultProviderId":"6b0f6c1e-2c7a-4e0b-9a51-3f2d8c7e4a10","providers":[`,
		`{"id":"6b0f6c1e-2c7a-4e0b-9a51-3f2d8c7e4a10","name":"alpha","apiUrl":"https://api.example.com","apiKey":"sk-alpha","officialSite":"https://example.com",`,
		`"tint":"rgba(0,0,0,0.1)","accent":"#0a84ff","position":1,`,
		`"supportedModels":{"claude-sonnet-4":true},"modelMapping":{"claude-*":"vendor/claude-*"},`,
		`"requestBodyReplacements":[{"path":"metadata.user_id","value":"fixed"}],`,
		`"proxyMode":"custom","proxyUrl":"socks5://127.0.0.1:1080","insecureSkipVerify":true}]},`,
		`"codexProfile":{"platform":"codex","defaultProviderId":null,"providers":[]},`,
		`"geminiProfile":{"platform":"gemini","defaultProviderId":null,"providers":[]}},`,
		`"ui":{"theme":"dark","locale":"zh"}}`,
	}, "")
	if string(got) != want {
		t.Fatalf("v2 snapshot wire format changed:\n got: %s\nwant: %s", got, want)
	}
}

// 夹具由 v1.0.0 加密生成，换算后的供应商标识必须与本地库迁移结果一致。
func TestDecryptSnapshotV1FromV1_0_0(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join("testdata", "snapshot_v1_from_v1.0.0.enc.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	snapshot, meta, err := DecryptSnapshot(payload, "fixture-pass")
	if err != nil {
		t.Fatalf("decrypt v1 snapshot: %v", err)
	}
	if meta.SchemaVersion != configsyncdomain.LegacySchemaVersionV1 || meta.AppVersion != "1.0.0" || meta.DeviceName != "v1-device" {
		t.Fatalf("unexpected v1 meta: %+v", meta)
	}

	claude := snapshot.Backend.ClaudeProfile
	alphaID := kernel.LegacyProviderID(kernel.PlatformClaude, "Alpha")
	kimiID := kernel.LegacyProviderID(kernel.PlatformClaude, "Kimi Coding")
	if len(claude.Providers) != 2 || claude.Providers[0].ID != alphaID || claude.Providers[1].ID != kimiID {
		t.Fatalf("claude ids not converted: %+v", claude.Providers)
	}
	if claude.DefaultProviderID == nil || *claude.DefaultProviderID != kimiID {
		t.Fatalf("default (int 3) must map to Kimi Coding %s, got %v", kimiID, claude.DefaultProviderID)
	}
	alpha, kimi := claude.Providers[0], claude.Providers[1]
	if alpha.APIKey != "sk-alpha" || alpha.APIURL != "https://alpha.example.com" ||
		len(alpha.ModelMappingSchemes) != 1 || alpha.ModelMappingSchemes[0].Mapping["claude-*"] != "vendor/claude-*" ||
		alpha.ActiveModelMappingScheme != "默认方案" {
		t.Fatalf("v1 fields lost: %+v", alpha)
	}
	if kimi.ProxyMode != "custom" || kimi.ProxyURL != "socks5://127.0.0.1:1080" || kimi.APIKey != "sk-kimi" {
		t.Fatalf("v1 fields lost: %+v", kimi)
	}

	codex := snapshot.Backend.CodexProfile
	codexAlpha := kernel.LegacyProviderID(kernel.PlatformCodex, "Alpha")
	if len(codex.Providers) != 1 || codex.Providers[0].ID != codexAlpha || codexAlpha == alphaID {
		t.Fatalf("两个平台的整数 ID 都是 1 且同名，换算后必须不同: %+v", codex.Providers)
	}
	if codex.DefaultProviderID != nil {
		t.Fatalf("codex had no default, got %v", *codex.DefaultProviderID)
	}
	if !snapshot.Backend.AppPreferences.ProxyEnabled || snapshot.UI.Theme != "dark" {
		t.Fatalf("preferences lost: %+v %+v", snapshot.Backend.AppPreferences, snapshot.UI)
	}
	for _, profile := range []routingdomain.RouteProfile{claude, codex, snapshot.Backend.GeminiProfile} {
		if err := profile.Normalize().Validate(); err != nil {
			t.Fatalf("converted profile must be restorable: %v", err)
		}
	}
}

// 部分 v1 快照还记录了整数来源标识。来源已移除时只保留展示名称。
func TestDecryptSnapshotV1TranslatesCopiedFromProviderID(t *testing.T) {
	plaintext := []byte(`{"backend":{"appPreferences":{},` +
		`"claudeProfile":{"platform":"claude","defaultProviderId":null,"providers":[` +
		`{"id":1,"name":"Source","apiUrl":"https://s.example","apiKey":"k","position":1},` +
		`{"id":2,"name":"Target","apiUrl":"https://t.example","apiKey":"k","position":2,"modelMappingSchemes":[` +
		`{"name":"Copied","mapping":{"a":"b"},"copiedFromProviderId":1,"copiedFromProviderName":"Source","copiedFromSchemeName":"S"},` +
		`{"name":"Orphan","mapping":{"c":"d"},"copiedFromProviderId":9,"copiedFromProviderName":"Gone","copiedFromSchemeName":"G"}]}]},` +
		`"codexProfile":{"platform":"codex","defaultProviderId":null,"providers":[]},` +
		`"geminiProfile":{"platform":"gemini","defaultProviderId":null,"providers":[]}},"ui":{}}`)
	payload, _, err := sealEnvelope(plaintext, configsyncdomain.LegacySchemaVersionV1, "pass", "dev", "1.0.1", time.Now())
	if err != nil {
		t.Fatalf("seal v1 payload: %v", err)
	}
	snapshot, _, err := DecryptSnapshot(payload, "pass")
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	schemes := snapshot.Backend.ClaudeProfile.Providers[1].ModelMappingSchemes
	if len(schemes) != 2 {
		t.Fatalf("unexpected schemes: %+v", schemes)
	}
	if want := kernel.LegacyProviderID(kernel.PlatformClaude, "Source"); schemes[0].CopiedFromProviderID != want {
		t.Fatalf("copied-from = %q, want %q", schemes[0].CopiedFromProviderID, want)
	}
	if schemes[1].CopiedFromProviderID != "" || schemes[1].CopiedFromProviderName != "Gone" {
		t.Fatalf("orphan must drop id but keep name: %+v", schemes[1])
	}
}

func TestDecryptSnapshotRejectsNewerSchemaVersion(t *testing.T) {
	payload, _, err := sealEnvelope([]byte(`{}`), configsyncdomain.SchemaVersion+1, "pass", "future", "9.0.0", time.Now())
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if _, _, err := DecryptSnapshot(payload, "pass"); !errors.Is(err, ErrSnapshotFromNewerVersion) {
		t.Fatalf("expected ErrSnapshotFromNewerVersion, got %v", err)
	}
}

func TestV3AuthenticatesDeviceAndHandlesInvalidEnvelope(t *testing.T) {
	raw, _, err := EncryptSnapshot(sampleSnapshot(), "pw", "test", "v3", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var envelope encryptedEnvelope
	if err = json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	for _, alter := range []func(*encryptedEnvelope){
		func(e *encryptedEnvelope) { e.DeviceName = "another" },
		func(e *encryptedEnvelope) { e.UpdatedAt = time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano) },
		func(e *encryptedEnvelope) { e.AppVersion = "changed" },
		func(e *encryptedEnvelope) { e.SchemaVersion = 2 },
		func(e *encryptedEnvelope) { e.Nonce = "AA==" },
		func(e *encryptedEnvelope) { e.Salt = "AA==" },
	} {
		changed := envelope
		alter(&changed)
		data, err := json.Marshal(changed)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = DecryptSnapshot(data, "pw"); err == nil {
			t.Fatal("accepted modified envelope")
		}
	}
}

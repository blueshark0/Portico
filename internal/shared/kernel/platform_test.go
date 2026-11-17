package kernel

import (
	"testing"
	"time"
)

func TestParsePlatform(t *testing.T) {
	for _, valid := range []string{"claude", "codex", "gemini"} {
		platform, err := ParsePlatform(valid)
		if err != nil {
			t.Fatalf("ParsePlatform(%q): %v", valid, err)
		}
		if platform.String() != valid {
			t.Fatalf("ParsePlatform(%q) = %q", valid, platform)
		}
	}
	if _, err := ParsePlatform("openai"); err == nil {
		t.Fatal("expected unknown platform to be rejected")
	}
}

func TestSessionTimeoutIsOneHourForAllPlatforms(t *testing.T) {
	for _, platform := range AllPlatforms() {
		if got := platform.SessionTimeout(); got != time.Hour {
			t.Fatalf("%s timeout = %v, want 1h", platform, got)
		}
	}
}

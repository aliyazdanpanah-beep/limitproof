package ai

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func envFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadKeepsSlotOrder(t *testing.T) {
	cfg, err := Load(envFile(t, "# c\nAI_TIMEOUT=5s\nAI_10_BASE_URL=https://b.test/v1\nAI_10_MODEL=m2\n"+
		"export AI_2_BASE_URL=\"https://a.test/v1\" \r\nAI_2_MODEL=m1 # note\nAI_2_API_KEY=k\nAI_3_BASE_URL=\nAI_3_MODEL=\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Providers) != 2 || cfg.Providers[0] != (Provider{"ai2", "https://a.test/v1", "k", "m1"}) ||
		cfg.Providers[1].Name != "ai10" || cfg.Timeout != 5*time.Second {
		t.Fatalf("got %+v", cfg)
	}
}

func TestLoadRejectsBadSettings(t *testing.T) {
	for _, text := range []string{
		"AI_1_MODEL=m\n",
		"AI_1_BASE_URL=https://a.test\n",
		"AI_1_BASE_URL=http://a.test\nAI_1_MODEL=m\nAI_1_API_KEY=k\n",
		"AI_TIMEOUT=soon\n",
	} {
		if _, err := Load(envFile(t, text)); err == nil {
			t.Errorf("%q was accepted", text)
		}
	}
}

func TestAddKeepsExistingLines(t *testing.T) {
	path := envFile(t, "OTHER=1")
	for _, model := range []string{"m1", "m2"} {
		if err := Add(path, Provider{"local", "http://localhost:11434/v1", "", model}); err != nil {
			t.Fatal(err)
		}
	}
	values, _ := readEnv(path)
	cfg, err := Load(path)
	if err != nil || values["OTHER"] != "1" || len(cfg.Providers) != 2 || cfg.Providers[1].Model != "m2" {
		t.Fatalf("got %+v %v %v", cfg, values, err)
	}
	if err := Add(path, Provider{"x", "https://a.test", "k\nAI_1_MODEL=evil", "m"}); err == nil {
		t.Fatal("a newline was accepted")
	}
}

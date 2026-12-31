package main

import (
	"os"
	"strings"
	"testing"

	"github.com/aliyazdanpanah-beep/limitproof/internal/ai"
)

func TestAISetup(t *testing.T) {
	t.Chdir(t.TempDir())
	// One good provider, one rejected, then a local one without a key.
	input := "first\nhttps://a.test/v1\nSECRET\nm1\ny\n\nnot-a-url\n\nm\ny\n\nhttp://localhost:11434/v1\n\nm2\nn\n"
	out, code := call(true, input, "--ai-setup")
	if code != 0 || strings.Contains(out, "SECRET") || !strings.Contains(out, "Not saved") {
		t.Fatal(code, out)
	}
	cfg, err := ai.Load(".env")
	if err != nil || len(cfg.Providers) != 2 || cfg.Providers[0].APIKey != "SECRET" || cfg.Providers[1].Name != "ai2" {
		t.Fatalf("%+v %v", cfg, err)
	}
	if info, err := os.Stat(".env"); err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatal(info.Mode(), err)
	}
}

func TestAISetupNeedsATerminal(t *testing.T) {
	for _, args := range [][]string{{"--ai-setup"}, {"--ai-setup", "extra"}} {
		if _, code := call(false, "", args...); code != 2 {
			t.Error(args, code)
		}
	}
}

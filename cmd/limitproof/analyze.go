package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aliyazdanpanah-beep/limitproof/internal/ai"
)

const analysisDir = "analysis"

// limitFormat matches limits such as 100/min, 10/s or 1000/hour.
var limitFormat = regexp.MustCompile(`^[1-9][0-9]{0,8}/(s|sec|second|m|min|minute|h|hour)$`)

// takeAIFlags removes the analysis flags from args. It leaves the values of
// other flags alone, and refuses misspelled forms so that they are not sent as
// a POST body.
func takeAIFlags(args []string) (rest []string, analyze bool, expected string, ok bool) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-H" || a == "--header" || a == "-X" || a == "--method":
			rest = append(rest, args[i:min(i+2, len(args))]...)
			i++
		case a == "--analyze":
			analyze = true
		case a == "--expected-limit":
			if i+1 == len(args) || !limitFormat.MatchString(args[i+1]) {
				return nil, false, "", false
			}
			i++
			expected = args[i]
		case strings.HasPrefix(a, "--analyze") || strings.HasPrefix(a, "--expected-limit") || strings.HasPrefix(a, "--ai-"):
			return nil, false, "", false
		default:
			rest = append(rest, a)
		}
	}
	return rest, analyze, expected, true
}

// loadProviders reads the configured providers and explains what is missing.
func loadProviders(out io.Writer) (ai.Config, bool) {
	cfg, err := ai.Load(envFile)
	switch {
	case err != nil:
		fmt.Fprintln(out, "Error in .env:", err)
	case len(cfg.Providers) == 0:
		fmt.Fprintln(out, "Error: no AI provider is configured. Run: limitproof --ai-setup")
	default:
		return cfg, true
	}
	return cfg, false
}

// analyzeReport sends the summary of a report to the providers and saves the
// answer. It returns the exit code: 0 done, 2 bad report, 3 could not save,
// 5 no answer, 130 interrupted.
func analyzeReport(ctx context.Context, cfg ai.Config, path, expected string, out io.Writer) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(out, "Error:", err)
		return 2
	}
	summary, err := ai.Summarize(data)
	if err != nil {
		fmt.Fprintln(out, "Error:", err)
		return 2
	}
	var hosts []string
	for _, p := range cfg.Providers {
		u, _ := url.Parse(p.BaseURL) // checked when loaded
		hosts = append(hosts, u.Host)
	}
	fmt.Fprintf(out, "\nSending the report summary for analysis (in this order: %s)...\n", strings.Join(hosts, ", "))
	result, err := ai.Analyze(ctx, cfg, summary, expected, func(p ai.Provider, err error) {
		fmt.Fprintf(out, "  %s failed: %s\n", p.Name, clean(err.Error()))
	})
	if ctx.Err() != nil {
		fmt.Fprintln(out, "Interrupted: no analysis was saved.")
		return 130
	}
	if err != nil {
		fmt.Fprintln(out, "Error:", err)
		return 5
	}
	saved, err := saveAnalysis(path, expected, result)
	if err != nil {
		fmt.Fprintln(out, "Error: could not save the analysis:", err)
		return 3
	}
	fmt.Fprintln(out, "Analysis:", saved)
	return 0
}

// saveAnalysis writes a new Markdown file named after the report.
func saveAnalysis(report, expected string, result ai.Result) (string, error) {
	_, statErr := os.Stat(analysisDir)
	if err := os.MkdirAll(analysisDir, 0o700); err != nil {
		return "", err
	}
	// Like the output folder, a new folder ignores itself in git.
	if errors.Is(statErr, fs.ErrNotExist) {
		if err := os.WriteFile(filepath.Join(analysisDir, ".gitignore"), []byte("*\n"), 0o600); err != nil {
			return "", err
		}
	}
	if expected == "" {
		expected = "not given"
	}
	text := fmt.Sprintf("# limitproof analysis\n\n- Report: %s\n- Provider: %s (%s)\n- Generated: %s\n"+
		"- Expected limit: %s\n\n> Written by AI. Check important points against the report.\n\n%s\n",
		filepath.Base(report), result.Provider.Name, result.Provider.Model,
		time.Now().UTC().Format(time.RFC3339), expected, strings.TrimSpace(result.Text))
	base := strings.TrimSuffix(filepath.Base(report), ".json")
	name := filepath.Join(analysisDir, base+".md")
	for i := 2; ; i++ {
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, fs.ErrExist) && i < 100 {
			name = filepath.Join(analysisDir, fmt.Sprintf("%s-%d.md", base, i))
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(text)
		return name, errors.Join(err, f.Close())
	}
}

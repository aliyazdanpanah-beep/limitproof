// Package ai asks OpenAI-compatible services to explain a limitproof report.
package ai

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const defaultTimeout = 90 * time.Second

// Provider is one model on one service.
type Provider struct {
	Name, BaseURL, APIKey, Model string
}

// Config holds the providers in the order they are tried.
type Config struct {
	Providers []Provider
	Timeout   time.Duration // for each provider
}

// Load reads the AI_<n>_* settings from an env file. A missing file gives a
// config without providers.
func Load(path string) (Config, error) {
	cfg := Config{Timeout: defaultTimeout}
	values, err := readEnv(path)
	if err != nil {
		return cfg, err
	}
	if text := values["AI_TIMEOUT"]; text != "" {
		if cfg.Timeout, err = time.ParseDuration(text); err != nil || cfg.Timeout <= 0 {
			return cfg, errors.New("AI_TIMEOUT must be a duration, such as 90s")
		}
	}
	for _, n := range slots(values) {
		prefix := fmt.Sprintf("AI_%d_", n)
		p := Provider{Name: values[prefix+"NAME"], BaseURL: values[prefix+"BASE_URL"],
			APIKey: values[prefix+"API_KEY"], Model: values[prefix+"MODEL"]}
		if p.Name == "" {
			p.Name = fmt.Sprintf("ai%d", n)
		}
		if err := p.Validate(); err != nil {
			return cfg, fmt.Errorf("AI_%d: %w", n, err)
		}
		cfg.Providers = append(cfg.Providers, p)
	}
	return cfg, nil
}

// Validate checks the settings of one provider. Errors never hold the values.
func (p Provider) Validate() error {
	for _, v := range []string{p.Name, p.BaseURL, p.APIKey, p.Model} {
		if strings.ContainsFunc(v, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(`"'#`, r)
		}) {
			return errors.New("values must not contain spaces, quotes or #")
		}
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("BASE_URL must start with http:// or https://")
	}
	if p.Model == "" {
		return errors.New("MODEL is missing")
	}
	ip := net.ParseIP(u.Hostname())
	local := u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())
	if u.Scheme == "http" && p.APIKey != "" && !local {
		return errors.New("an API key is only sent over https (or to localhost)")
	}
	return nil
}

// Add appends a provider to the env file, keeping what is already there.
func Add(path string, p Provider) error {
	if err := p.Validate(); err != nil {
		return err
	}
	values, err := readEnv(path)
	if err != nil {
		return err
	}
	next := 1
	if used := slots(values); len(used) > 0 {
		next = used[len(used)-1] + 1
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "\nAI_%[1]d_NAME=%[2]s\nAI_%[1]d_BASE_URL=%[3]s\nAI_%[1]d_API_KEY=%[4]s\nAI_%[1]d_MODEL=%[5]s\n",
		next, p.Name, p.BaseURL, p.APIKey, p.Model)
	// The file holds keys, so only the owner may read it.
	return errors.Join(err, f.Chmod(0o600), f.Close())
}

// slots returns the numbers of the providers that have a URL or a model.
func slots(values map[string]string) []int {
	found := map[int]bool{}
	for key, value := range values {
		rest, ok := strings.CutPrefix(key, "AI_")
		number, field, _ := strings.Cut(rest, "_")
		n, err := strconv.Atoi(number)
		if ok && err == nil && n > 0 && value != "" && (field == "BASE_URL" || field == "MODEL") {
			found[n] = true
		}
	}
	return slices.Sorted(maps.Keys(found))
}

// readEnv reads KEY=value lines. A later line wins.
func readEnv(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "export ")
		key, value, found := strings.Cut(line, "=")
		if !found || strings.HasPrefix(line, "#") {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) > 1 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		} else if i := strings.Index(value, " #"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		} else if strings.HasPrefix(value, "#") {
			value = ""
		}
		values[strings.TrimSpace(key)] = value
	}
	return values, nil
}

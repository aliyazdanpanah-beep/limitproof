// Command limitproof sends a number of GET or POST requests to an address and
// reports what the server answered, including its rate-limit errors.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/aliyazdanpanah-beep/limitproof/internal/engine"
)

const (
	// maxCount is the most requests one run sends.
	maxCount    = 5000
	concurrency = 10
	rate        = 50 // requests started per second
	timeout     = 5 * time.Second
)

const usage = `Usage: limitproof URL COUNT [BODY] [--yes]

Sends COUNT requests to URL. Without BODY they are GET requests. With BODY
they are POST requests: BODY can be JSON, or form fields written as
name=value&name=value. Use '{}' for a POST that needs no data.
COUNT is 1 to 5000. --yes skips the permission question.
Run without arguments to be asked for the values.`

func main() {
	info, err := os.Stdin.Stat()
	terminal := err == nil && info.Mode()&os.ModeCharDevice != 0
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop) // a second Ctrl+C kills the process
	os.Exit(run(ctx, os.Args[1:], bufio.NewReader(os.Stdin), terminal, os.Stdout))
}

// run returns the exit code: 0 done, 2 wrong input, 3 internal error,
// 4 not permitted, 130 interrupted.
func run(ctx context.Context, args []string, in *bufio.Reader, terminal bool, out io.Writer) int {
	yes := slices.Contains(args, "--yes")
	args = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--yes" })

	ask := func(question string) string {
		fmt.Fprint(out, question)
		// Read in the background so that Ctrl+C works while waiting.
		answer := make(chan string, 1)
		go func() {
			line, _ := in.ReadString('\n')
			answer <- strings.TrimSpace(line)
		}()
		select {
		case line := <-answer:
			return line
		case <-ctx.Done():
			return ""
		}
	}
	if len(args) == 0 && terminal {
		args = []string{ask("URL: "), ask("Number of requests: "), ask("Body for POST, JSON or name=value&name=value (Enter to send GET): ")}
	}
	if len(args) < 2 || len(args) > 3 {
		fmt.Fprintln(out, usage)
		return 2
	}

	target, err := url.Parse(args[0])
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		fmt.Fprintln(out, "Error: the URL must start with http:// or https://")
		return 2
	}
	count, err := strconv.Atoi(args[1])
	if err != nil || count < 1 || count > maxCount {
		fmt.Fprintf(out, "Error: the number of requests must be from 1 to %d\n", maxCount)
		return 2
	}

	method, body, contentType := http.MethodGet, "", ""
	if len(args) == 3 && args[2] != "" {
		var ok bool
		method = http.MethodPost
		if body, contentType, ok = encodeBody(args[2]); !ok {
			// The body is not echoed: it may contain a password.
			fmt.Fprintln(out, `Error: the body must be JSON, such as '{"name":"ali"}', or form fields, such as 'username=ali&password=1234'`)
			return 2
		}
	}

	if !yes && !loopback(target) {
		ok := false
		if terminal {
			warning := ""
			if method == http.MethodPost {
				warning = " POST requests may create real data."
			}
			answer := ask(fmt.Sprintf("This sends %d %s requests to %s.%s\n"+
				"Do you own this service or have permission to test it? [y/N] ", count, method, target.Host, warning))
			ok = strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")
		}
		if !ok {
			fmt.Fprintln(out, "Stopped: not confirmed (use --yes in scripts).")
			return 4
		}
	}

	fmt.Fprintf(out, "\nSending %d %s requests...\n", count, method)
	cfg := engine.Config{URL: args[0], Method: method, Requests: count,
		Concurrency: concurrency, Rate: rate, Timeout: timeout}
	if method == http.MethodPost {
		cfg.Body = []byte(body)
		cfg.Header = http.Header{"Content-Type": {contentType}}
	}
	result, err := engine.Run(ctx, cfg)
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(out, "Error:", err)
		return 3
	}
	report(out, method, count, result.Samples)
	if ctx.Err() != nil {
		fmt.Fprintln(out, "\nInterrupted: the results are partial.")
		return 130
	}
	return 0
}

// encodeBody works out which kind of body the user typed. Form values are
// taken literally and encoded here, so only "&" cannot appear inside one.
func encodeBody(text string) (body, contentType string, ok bool) {
	if json.Valid([]byte(text)) {
		return text, "application/json", true
	}
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		return "", "", false // broken JSON, not a form
	}
	form := url.Values{}
	for _, pair := range strings.Split(text, "&") {
		name, value, found := strings.Cut(pair, "=")
		if !found || name == "" {
			return "", "", false
		}
		form.Add(name, value)
	}
	return form.Encode(), "application/x-www-form-urlencoded", true
}

func loopback(u *url.URL) bool {
	ip := net.ParseIP(u.Hostname())
	return strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
}

// report prints the answers for one method.
func report(out io.Writer, method string, planned int, samples []engine.Sample) {
	statuses := map[int]int{}
	failures := map[engine.ErrorClass]int{}
	messages := map[int]string{} // first error body per status
	var limited *engine.Sample
	for i, s := range samples {
		if s.Status == 0 {
			failures[s.Error]++
			continue
		}
		statuses[s.Status]++
		if text := clean(s.ErrorBody); text != "" && messages[s.Status] == "" {
			messages[s.Status] = text
		}
		if s.Status == http.StatusTooManyRequests && limited == nil {
			limited = &samples[i]
		}
	}

	fmt.Fprintf(out, "%s: %d of %d sent\n", method, len(samples), planned)
	for _, code := range slices.Sorted(maps.Keys(statuses)) {
		fmt.Fprintf(out, "  %d %-22s %d\n", code, http.StatusText(code), statuses[code])
		if messages[code] != "" {
			fmt.Fprintf(out, "      server says: %s\n", messages[code])
		}
	}
	for _, class := range slices.Sorted(maps.Keys(failures)) {
		fmt.Fprintf(out, "  No response (%s): %d\n", class, failures[class])
	}
	if limited == nil {
		fmt.Fprintln(out, "  Rate limit: no 429 response was received.")
		return
	}
	fmt.Fprintf(out, "  Rate limit: yes, %d requests got 429, starting at request #%d.\n",
		statuses[http.StatusTooManyRequests], limited.Seq+1)
	if wait := clean(limited.Headers.Get("Retry-After")); wait != "" {
		fmt.Fprintf(out, "  Retry-After: %s\n", wait)
	}
}

// clean puts server text on one line and removes control characters, so that a
// server cannot send escape sequences to the terminal.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	return strings.Join(strings.Fields(s), " ")
}

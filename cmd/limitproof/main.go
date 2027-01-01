// Command limitproof sends a number of GET, POST, PUT or DELETE requests to an
// address and reports what the server answered, including its rate-limit errors.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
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
	"sync/atomic"
	"time"
	"unicode"

	"github.com/aliyazdanpanah-beep/limitproof/internal/ai"
	"github.com/aliyazdanpanah-beep/limitproof/internal/engine"
)

const (
	// maxCount is the most requests one run sends.
	maxCount    = 5000
	concurrency = 10
	rate        = 50 // requests started per second
	timeout     = 5 * time.Second
	maxMessage  = 300 // characters of a server message that are printed
)

const usage = `Usage: limitproof URL COUNT [BODY] [-X METHOD] [-H 'Name: value']... [--yes]

Sends COUNT requests to URL. Without -X they are GET requests, or POST
requests when there is a BODY. -X (or --method) chooses GET, POST, PUT or
DELETE. BODY can be JSON, or form fields written as name=value&name=value.
GET takes no BODY.
COUNT is 1 to 5000. -H adds a header and can be repeated.
A detailed JSON report of every run is saved in the output folder. --yes skips the permission question.
Run without arguments to be asked for the values.

AI analysis (optional):
  limitproof --ai-setup                adds AI services to .env
  limitproof URL COUNT --analyze       tests, then writes analysis/<report>.md
  limitproof analyze output/FILE.json  analyzes an earlier report
  --expected-limit 100/min             tells the AI the limit you intended`

func main() {
	info, err := os.Stdin.Stat()
	terminal := err == nil && info.Mode()&os.ModeCharDevice != 0
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	context.AfterFunc(ctx, stop) // a second Ctrl+C kills the process
	os.Exit(run(ctx, os.Args[1:], bufio.NewReader(os.Stdin), terminal, os.Stdout))
}

var methods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete}

// dataWarnings is added to the permission question.
var dataWarnings = map[string]string{
	http.MethodPost:   " POST requests may create real data.",
	http.MethodPut:    " PUT requests may overwrite real data.",
	http.MethodDelete: " DELETE requests may delete real data.",
}

// run returns the exit code: 0 done, 2 wrong input, 3 internal error,
// 4 not permitted, 5 no AI answer, 130 interrupted.
func run(ctx context.Context, args []string, in *bufio.Reader, terminal bool, out io.Writer) int {
	ask := asker(ctx, in, out)
	if len(args) > 0 && args[0] == "--ai-setup" {
		if len(args) != 1 {
			fmt.Fprintln(out, usage)
			return 2
		}
		return setupAI(ctx, ask, terminal, out)
	}

	if len(args) > 0 && args[0] == "analyze" {
		rest, _, expected, ok := takeAIFlags(args[1:])
		if !ok || len(rest) != 1 {
			fmt.Fprintln(out, usage)
			return 2
		}
		cfg, ready := loadProviders(out)
		if !ready {
			return 2
		}
		return analyzeReport(ctx, cfg, rest[0], expected, out)
	}

	args, analyze, expected, ok := takeAIFlags(args)
	if !ok || (expected != "" && !analyze) {
		fmt.Fprintln(out, usage)
		return 2
	}
	// Check the providers before anything is sent to the tested server.
	var providers ai.Config
	if analyze {
		var ready bool
		if providers, ready = loadProviders(out); !ready {
			return 2
		}
	}
	args, headerLines, method, yes, ok := splitFlags(args)
	if !ok {
		fmt.Fprintln(out, usage)
		return 2
	}
	if len(args) == 0 && terminal {
		args = []string{ask("URL: "), ask("Number of requests: ")}
		if method == "" {
			method = ask("Method, GET, POST, PUT or DELETE (Enter: GET without a body, POST with one): ")
		}
		if !strings.EqualFold(method, http.MethodGet) {
			args = append(args, ask("Body, JSON or name=value&name=value (Enter for none): "))
		}
		for ctx.Err() == nil {
			line := ask("Header, 'Name: value' (Enter to finish): ")
			if line == "" {
				break
			}
			headerLines = append(headerLines, line)
		}
		if ctx.Err() != nil {
			return 130
		}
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

	method = strings.ToUpper(method)
	if method != "" && !slices.Contains(methods, method) {
		fmt.Fprintln(out, "Error: the method must be GET, POST, PUT or DELETE")
		return 2
	}
	body, contentType := "", ""
	typedBody := "" // before form encoding, for redaction
	if len(args) == 3 && args[2] != "" {
		if method == http.MethodGet {
			fmt.Fprintln(out, "Error: GET takes no body")
			return 2
		}
		if method == "" {
			method = http.MethodPost
		}
		typedBody = args[2]
		if body, contentType, ok = encodeBody(args[2]); !ok {
			// The body is not echoed: it may contain a password.
			fmt.Fprintln(out, `Error: the body must be JSON, such as '{"name":"ali"}', or form fields, such as 'username=ali&password=1234'`)
			return 2
		}
	}

	if method == "" {
		method = http.MethodGet
	}

	header, err := parseHeaders(headerLines)
	if err != nil {
		fmt.Fprintln(out, "Error:", err)
		return 2
	}
	if contentType != "" && header.Get("Content-Type") == "" {
		header.Set("Content-Type", contentType)
	}

	if !yes && !loopback(target) {
		ok = false
		if terminal {
			warning := dataWarnings[method]
			answer := ask(fmt.Sprintf("This sends %d %s requests to %s.%s\n"+
				"Do you own this service or have permission to test it? [y/N] ", count, method, target.Host, warning))
			ok = strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes")
		}
		if !ok {
			fmt.Fprintln(out, "Stopped: not confirmed (use --yes in scripts).")
			return 4
		}
	}

	// Create the report first, so that a problem shows before anything is sent.
	reportFile, err := createReport(method, target, time.Now())
	if err != nil {
		fmt.Fprintln(out, "Error:", err)
		return 3
	}
	defer reportFile.Close()

	fmt.Fprintf(out, "\nSending %d %s requests...\n", count, method)
	cfg := engine.Config{URL: args[0], Method: method, Requests: count,
		Header: header, Concurrency: concurrency, Rate: rate, Timeout: timeout}
	if body != "" {
		cfg.Body = []byte(body)
	}
	var done atomic.Int64
	cfg.OnDone = func() { done.Add(1) }
	stopProgress := func() {}
	if isTerminal(out) {
		stopProgress = startProgress(out, count, &done)
	}
	result, err := engine.Run(ctx, cfg)
	stopProgress()
	if err != nil && ctx.Err() == nil {
		_ = reportFile.Close()
		_ = os.Remove(reportFile.Name()) // do not leave an empty report
		fmt.Fprintln(out, "Error:", err)
		return 3
	}
	hide := newRedactor(header, typedBody, target.Query(), target.User)
	report(out, method, count, result.Samples, hide)
	set := settings{Method: method, URL: reportURL(target), Planned: count, Concurrency: concurrency, Rate: rate,
		TimeoutMS: timeout.Milliseconds(), ContentType: contentType,
		HeaderNames: slices.AppendSeq([]string{}, maps.Keys(header))}
	slices.Sort(set.HeaderNames)
	data := buildReport(set, result.Samples, ctx.Err() == nil && len(result.Samples) == count, hide)
	if err := errors.Join(writeJSON(reportFile, data), reportFile.Close()); err != nil {
		fmt.Fprintln(out, "Error: could not write the report:", err)
		return 3
	}
	fmt.Fprintln(out, "Report:", reportFile.Name())
	if ctx.Err() != nil {
		fmt.Fprintln(out, "\nInterrupted: the results are partial.")
		return 130
	}
	if analyze {
		return analyzeReport(ctx, providers, reportFile.Name(), expected, out)
	}
	return 0
}

// asker returns a function that prints a question and reads one line.
func asker(ctx context.Context, in *bufio.Reader, out io.Writer) func(string) string {
	return func(question string) string {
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
}

// splitFlags separates the flags from the positional values.
func splitFlags(args []string) (values, headers []string, method string, yes, ok bool) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--yes":
			yes = true
		case "-H", "--header":
			if i+1 == len(args) {
				return nil, nil, "", false, false
			}
			i++
			headers = append(headers, args[i])
		case "-X", "--method":
			if i+1 == len(args) || args[i+1] == "" {
				return nil, nil, "", false, false
			}
			i++
			method = args[i]
		default:
			// "-XPUT" or "--method=PUT" must not be sent as a POST body.
			if strings.HasPrefix(args[i], "-X") || strings.HasPrefix(args[i], "--method") {
				return nil, nil, "", false, false
			}
			values = append(values, args[i])
		}
	}
	return values, headers, method, yes, true
}

// parseHeaders reads "Name: value" lines. Errors give the position and never
// the text, because a header often holds a secret.
func parseHeaders(lines []string) (http.Header, error) {
	header := http.Header{}
	for i, line := range lines {
		name, value, found := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		if !found || !validName(name) || strings.ContainsFunc(value, func(r rune) bool { return r != '\t' && unicode.IsControl(r) }) {
			return nil, fmt.Errorf("header %d must look like 'Name: value'", i+1)
		}
		header.Add(name, value)
	}
	return header, nil
}

// validName reports whether name is a legal HTTP header name.
func validName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("!#$%&'*+-.^_`|~", r))
	})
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
func report(out io.Writer, method string, planned int, samples []engine.Sample, hide *redactor) {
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
		if messages[s.Status] == "" && s.ErrorBody != "" {
			// Hide first and cut afterwards: a cut secret would not match.
			messages[s.Status] = shorten(clean(hide.redact(s.ErrorBody)))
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
	if wait := clean(hide.redact(limited.Headers.Get("Retry-After"))); wait != "" {
		fmt.Fprintf(out, "  Retry-After: %s\n", wait)
	}
}

// shorten limits how much of a server message is printed.
func shorten(s string) string {
	runes := []rune(s)
	if len(runes) <= maxMessage {
		return s
	}
	return string(runes[:maxMessage]) + "..."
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

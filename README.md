# limitproof

**Test HTTP API behavior under load. Understand rate limits. Inspect every response.**

LimitProof is a lightweight HTTP API testing tool written in Go.
It sends controlled concurrent requests to an endpoint and helps you
inspect response statuses, rate-limit behavior, request latency,
network errors, and server responses.

It also generates a detailed JSON report for every run, making it
easier to analyze API behavior and investigate rate-limiting issues.

> Only test services that you own or have permission to test.
> POST, PUT and DELETE requests may create, change or delete real data.

## Build

Needs Go 1.25 or newer.

```bash
go build ./cmd/limitproof
```

## Use

LimitProof provides two ways to run API tests: **command-line mode** and **interactive mode**.

### 1. Interactive mode

Run the program without arguments:

```bash
go run ./cmd/limitproof
```

LimitProof will guide you through entering the target URL, request count, method, body, and custom headers. Leave the method empty to send GET without a body and POST with one.

Interactive mode is useful when you don't want credentials or tokens included in your shell command history.

### 2. Command-line mode

Pass the target URL and request count as arguments:

```bash
go run ./cmd/limitproof https://api.example.com/path 1000
```

You can optionally provide a request body. Providing a body automatically switches the method from GET to POST. Use `-X` or `--method` to choose `GET`, `POST`, `PUT` or `DELETE`; `GET` takes no body.

```bash
# GET request
go run ./cmd/limitproof http://localhost:8000/users 100

# POST with JSON
go run ./cmd/limitproof http://localhost:8000/login 100 '{"username":"test","password":"1234"}'

# POST with form data
go run ./cmd/limitproof http://localhost:8000/login 100 'username=test&password=1234'

# PUT
go run ./cmd/limitproof http://localhost:8000/users/1 100 '{"name":"ali"}' -X PUT

# DELETE
go run ./cmd/limitproof http://localhost:8000/users/1 100 -X DELETE
```

Use `-H` or `--header` to add custom headers. Multiple headers are supported.

```bash
go run ./cmd/limitproof http://localhost:8000/me 100 -H 'Authorization: Bearer TOKEN'
```


### Output

LimitProof displays a progress bar when running in a terminal and saves a detailed JSON report in the `output/` directory.

For non-interactive runs against non-local targets, use `--yes` to skip the permission confirmation prompt. This option does not verify authorization.

### Tokens and API keys

Add headers with `-H`, as often as needed. They are sent with every method.

```bash
./limitproof http://127.0.0.1:8000/me 100 -H 'Authorization: Bearer TOKEN' -H 'X-API-Key: KEY'
```

Or run `./limitproof` with no arguments and it asks for the values, including headers.
This keeps tokens and passwords out of your shell history.

Values you send in headers or in the body are replaced by `REDACTED` in server messages.
Fields that look secret (password, token, key and similar) are hidden at any length, other
values from 6 characters. A server that returns a transformed copy, such as a hash or
base64, cannot be detected, so still check a message before sharing it.

### JSON report

The terminal shows a progress bar and then a summary. The detailed data of every run is
saved automatically in `output/`, under the folder you run the command from, for example
`output/20261229-143015-GET-api-v1-users.json`. Git ignores these files. The fields are
described in [docs/json-report.md](docs/json-report.md).

The file name contains the URL path. Delete reports you no longer need.

## AI analysis (optional)

An AI service can explain a report. Any OpenAI-compatible chat API works.

```bash
limitproof --ai-setup                                   # add services to .env
limitproof http://localhost:8000/api 200 --analyze --expected-limit 100/min
limitproof analyze output/<report>.json                 # an earlier report
```

- The answer is saved as Markdown in `analysis/`.
- Providers are tried in the order they were added. A connection error, timeout, HTTP error
  (401, 403, 404, 429, 500 and so on) or unusable answer moves on to the next one.
- Only the totals of the report are sent, not the list of single requests. They include the
  tested URL (with secrets hidden) and rate-limit headers, so use a service you trust.
- `.env` is read from the current folder and holds keys as plain text. Do not commit it, and
  do not run `--analyze` in a folder whose `.env` you did not write.
- Without `--expected-limit` the AI does not judge whether the limit is correct.
- On Windows the API key is visible while you type it.
- Exit code 5 means the test ran but no provider answered.

## Try it locally

```bash
go run ./examples/testserver          # terminal 1
./limitproof http://127.0.0.1:8080 200   # terminal 2
```

## Fixed behaviour

- 1 to 5000 requests per run. All of them are sent, even if the server keeps failing.
- At most 10 in flight and 50 started per second, with a 5 second timeout.
- GET, POST, PUT and DELETE are supported, not PATCH.
- Redirects are not followed. There are no retries, apart from what `net/http` does itself
  on a broken reused connection.
- Up to 300 characters of an error response are shown. Check them before sharing a report.

## License

MIT

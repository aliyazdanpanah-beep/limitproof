# limitproof

Give it an address and a number. It sends that many GET requests, or POST requests if you
give a body, and shows what the server answered, including rate-limit errors.

> Only test services that you own or have permission to test. POST requests may create real data.

## Build

Needs Go 1.25 or newer.

```bash
go build ./cmd/limitproof
```

## Use

```bash
./limitproof https://api.example.com/path 1000
```

The third value is an optional body, and it decides the method:

| Body | Method |
|---|---|
| none | GET |
| `{}`, other JSON, or `name=value&name=value` | POST |

A form value cannot contain `&`, and file uploads are not supported.

```bash
./limitproof http://127.0.0.1:8000/login 100 '{"username":"test","password":"test"}'
./limitproof http://127.0.0.1:8000/token 100 'username=test&password=test'
```

### Tokens and API keys

Add headers with `-H`, as often as needed. They are sent with GET and POST.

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

## Try it locally

```bash
go run ./examples/testserver          # terminal 1
./limitproof http://127.0.0.1:8080 200   # terminal 2
```

## Fixed behaviour

- 1 to 5000 requests per run. All of them are sent, even if the server keeps failing.
- At most 10 in flight and 50 started per second, with a 5 second timeout.
- Only GET and POST are supported, not PUT, PATCH or DELETE.
- Redirects are not followed. There are no retries, apart from what `net/http` does itself
  on a broken reused connection.
- Up to 300 characters of an error response are shown. Check them before sharing a report.

## License

MIT

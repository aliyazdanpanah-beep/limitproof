# limitproof

Give it an address and a number. It sends that many GET requests and then that many POST
requests, and shows what the server answered, including rate-limit errors.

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

Add a body for the POST requests as an optional third value, as JSON or as form fields
(`application/x-www-form-urlencoded`). The default is `{}`. A form value cannot contain `&`,
and file uploads are not supported.

```bash
./limitproof http://127.0.0.1:8000/login 100 '{"username":"test","password":"test"}'
./limitproof http://127.0.0.1:8000/token 100 'username=test&password=test'
```

Or run `./limitproof` with no arguments and it asks for the values.

## Try it locally

```bash
go run ./examples/testserver          # terminal 1
./limitproof http://127.0.0.1:8080 200   # terminal 2
```

## Fixed behaviour

- 1 to 5000 requests per method. All of them are sent, even if the server keeps failing.
- At most 10 in flight and 50 started per second, with a 5 second timeout.
- GET runs first, so a limit shared by both methods may already be used up when POST starts.
- No custom headers, so protected endpoints will answer 401 or 403.
- Redirects are not followed. There are no retries, apart from what `net/http` does itself
  on a broken reused connection.
- The first 300 bytes of an error response are shown. Check them before sharing a report.

## License

MIT

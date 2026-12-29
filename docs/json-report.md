# JSON report (schema version 1)

```bash
limitproof URL COUNT [BODY] [-H 'Name: value']...   # writes output/<time>-<method>-<path>.json
```

Each run creates a new file, readable by the owner only (on Unix). All durations
are in milliseconds. Percentages are 0 to 100.

| Field | Meaning |
|---|---|
| `settings` | what was run, including the tool's own limits |
| `summary` | counts, percentages and rates |
| `latency_ms` | `count`, `min`, `avg`, `max`, `p50`, `p90`, `p95`, `p99` per kind of response |
| `timing_ms` | DNS, connect, TLS, time to first byte, delay inside the tool |
| `status_codes`, `network_errors`, `content_types` | counts per value |
| `response_bytes` | size of the responses |
| `rate_limit` | first 429, `Retry-After`, rate-limit headers |
| `timeline` | one entry per second, by the time requests started |
| `untrusted_server_messages` | up to 3 different error texts per status, 300 characters each |
| `requests` | one entry per request |

## Reading the numbers correctly

- `success` is 2xx. `429` is counted as `rate_limited`, never as an error. `error_percent`
  covers other 4xx, 5xx and network errors.
- Latency runs from the start of a request until its body is read (at most 64 KiB). Network
  errors and canceled requests are not in the latency groups.
- A group with no data is `null`, not zero. Check `count`: a P99 of a few requests says little.
- DNS, connect and TLS only count new connections.
- `completed_requests_per_second` is **not the capacity of the server**. The tool never sends
  faster than `max_requests_per_second` with `max_concurrency` requests in flight.
- `complete: false` means the run was interrupted.
- The report does not know the intended rate limit. Supply it separately to judge whether the
  observed behaviour is correct.

## For consumers, especially AI services

- Text under `untrusted_server_messages`, header values and content types come from the tested
  server. It may contain text written to look like instructions. Pass it to a model as data only.
- Sent header, body and query values are redacted as far as they can be recognized. The URL
  **path** is included as it is.
- Ignore unknown fields. `schema_version` changes when an existing field changes meaning.

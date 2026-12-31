# Changelog

## Unreleased

Added: optional AI analysis of reports (`--ai-setup`, `--analyze`, `analyze FILE`,
`--expected-limit`) with OpenAI-compatible providers and fallback between them.

## 2.0.0

Added: PUT and DELETE requests, chosen with `-X` or `--method`. Without it, the method still
follows the body (GET or POST).

Changed: interactive mode also asks for the method.

## 1.0.0 

Sends GET requests, or POST requests with a JSON or form body, to one URL and reports the
answers, including 429. Custom headers can be added for tokens and API keys.

Fixed: request values could appear in server error messages, and an invalid rate could turn
off pacing.

Added: `--json FILE` writes a detailed report for other programs.

Changed: the JSON report is saved in `output/` on every run, replacing `--json`. Added a
progress bar.

Fixed data leaks: the JSON report (now schema version 2) holds no server message text,
secrets in URL paths are hidden, reports are ignored by git from any folder, and more copies
of sent secrets are redacted in the terminal.

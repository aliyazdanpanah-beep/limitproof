# Changelog

## 0.1.0 (unreleased)

Sends GET requests, or POST requests with a JSON or form body, to one URL and reports the
answers, including 429. Custom headers can be added for tokens and API keys.

Fixed: request values could appear in server error messages, and an invalid rate could turn
off pacing.

Added: `--json FILE` writes a detailed report for other programs.

Changed: the JSON report is saved in `output/` on every run, replacing `--json`. Added a
progress bar.

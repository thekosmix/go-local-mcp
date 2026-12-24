# Changelog

## v1.1.0 (2026-12-24)
- **Security:** Default bind address changed from `0.0.0.0:8080` to `127.0.0.1:8080`; non-loopback binds now require `MCP_BEARER_TOKEN` (unless `ALLOW_UNAUTH_LAN=1`).
- **Security:** Locked `read_local_document` to `ALLOWED_DIRS` with symlink resolution, traversal blocking, and binary file rejection.
- **Security:** Added full SSRF protection (scheme, hostname, pre-dial IP, and redirect validation) and 2 MB body cap to `fetch_url_content`.
- **Security:** Restricted default CORS to loopback origins (configurable via `CORS_ORIGINS`).
- Added `DISABLE_WEB_TOOLS=1` option for clean pairing alongside Pocket Runner.
- Added security test suite (`security_test.go`), GitHub Actions CI & Release workflows, and repositioned README.

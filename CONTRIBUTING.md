# Contributing to go-local-mcp

Thanks for contributing to **go-local-mcp**!

## Security Rules
- Keep loopback (`127.0.0.1`) as the default bind address and require authentication (`MCP_BEARER_TOKEN`) for non-loopback binds unless explicitly overridden.
- Maintain strict `ALLOWED_DIRS` symlink-resolved containment in `read_local_document.go`.
- Preserve SSRF IP/hostname/redirect checks in `fetch_url_content.go`.

## Running Checks
```bash
go vet ./...
go test -v -race ./...
go build .
```

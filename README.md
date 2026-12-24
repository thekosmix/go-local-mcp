# go-local-mcp

[![CI](https://github.com/thekosmix/go-local-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/thekosmix/go-local-mcp/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/thekosmix/go-local-mcp)](https://github.com/thekosmix/go-local-mcp/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

A lightweight, **hardened desktop companion MCP (Model Context Protocol) server** written in Go — designed to pair with **[OlliteRT-WebUI](https://github.com/thekosmix/OlliteRT-WebUI)** and **[Pocket Runner](https://github.com/thekosmix/pocket-runner)** when you want your local LLM to safely read desktop documents inside allowed folders (and optionally bridge web lookup or Pocket Runner execution from your workstation).

> **Which server do I need?**
> - For on-device sandboxed code execution (`py`, `js`, `go`, `c`, `sql`, `jq`, `php`, `ruby`, `wasm`) + web search/fetch directly from your Android phone, connect **[OlliteRT-WebUI](https://github.com/thekosmix/OlliteRT-WebUI)** straight to **[Pocket Runner](https://github.com/thekosmix/pocket-runner)**.
> - Add **`go-local-mcp`** on your laptop/desktop when you also want **sandboxed local document reading** (`read_local_document` locked to `ALLOWED_DIRS`) or a single desktop Streamable-HTTP MCP bridge.

---

## Tools Exposed

1. **`read_local_document`** *(always enabled, sandboxed)*
   - Safely reads local text/markdown files **strictly inside `ALLOWED_DIRS`** (resolves symlinks, blocks `..` traversal, rejects binary files, and truncates safely at 15 KB to protect small-model context windows).
   - **Input:** `file_path` (relative to the first allowed directory, or absolute path inside `ALLOWED_DIRS`).
2. **`code_compiler`**
   - Proxies source code (`py`, `js`, `go`, `c`, `sql`, `jq`, `php`, `ruby`) to a **[Pocket Runner](https://github.com/thekosmix/pocket-runner)** `/v1/run` server.
   - **Input:** `language`, `code`, optional `input` / `stdin`, optional `timeout_ms`.
3. **`search`** *(optional; disable with `DISABLE_WEB_TOOLS=1` when using Pocket Runner's search)*
   - Queries DuckDuckGo HTML for quick text snippets.
4. **`fetch_url_content`** *(optional; disable with `DISABLE_WEB_TOOLS=1`)*
   - Fetches public `http`/`https` pages with a built-in **SSRF guard** (blocks localhost, RFC1918 LAN, link-local, CGNAT, and unsafe redirects) and extracts clean text.

---

## Security Defaults

| Control | Behavior |
| :--- | :--- |
| **Loopback Bind by Default** | Listens on `127.0.0.1:8080` by default. Refuses to bind non-loopback addresses (e.g. `0.0.0.0`) unless `MCP_BEARER_TOKEN` is set (or explicitly overridden with `ALLOW_UNAUTH_LAN=1`). |
| **Filesystem Sandbox** | `read_local_document` only accesses regular text files inside `ALLOWED_DIRS` (defaults to the current working directory if unset). Symlinks escaping `ALLOWED_DIRS` are blocked. |
| **SSRF Protection** | `fetch_url_content` validates hostnames, resolved IPs before dialing, and redirect targets against private/loopback/link-local ranges. |
| **Strict CORS** | Allows loopback browser origins (`localhost`, `127.0.0.1`, `[::1]`) by default; extend explicitly via `CORS_ORIGINS`. |

---

## Quick Start

### Option A: Download a Prebuilt Binary
Grab the binary for your OS from **[GitHub Releases](https://github.com/thekosmix/go-local-mcp/releases)**.

### Option B: Build from Source
Requires **Go 1.22+**:
```bash
git clone https://github.com/thekosmix/go-local-mcp.git
cd go-local-mcp
go test -v ./...
go build -o go-local-mcp .
```

### Run Locally
```bash
# Share only specific folders with your local LLM
ALLOWED_DIRS="$HOME/Documents/notes:$HOME/git/my-project" \
POCKET_RUNNER_URL="http://192.168.1.42:8090" \
POCKET_RUNNER_TOKEN="<your-pocket-runner-token>" \
./go-local-mcp
```

If you already connect `OlliteRT-WebUI` directly to Pocket Runner for web search/fetch, set `DISABLE_WEB_TOOLS=1` so `go-local-mcp` avoids registering duplicate web tools:
```bash
ALLOWED_DIRS="$HOME/Documents/notes" DISABLE_WEB_TOOLS=1 PORT=8088 ./go-local-mcp
```

---

## Environment Variables

| Variable | Default | Description |
| :--- | :--- | :--- |
| `HOST` | `127.0.0.1` | Bind host (`127.0.0.1` recommended). |
| `PORT` | `8080` | Listen port (or `host:port`). |
| `ALLOWED_DIRS` | Current directory | Colon-separated (Unix) or semicolon-separated (Windows) list of directories readable by `read_local_document`. |
| `MCP_BEARER_TOKEN` | *(empty)* | Required Bearer token for all HTTP requests (required when binding non-loopback unless `ALLOW_UNAUTH_LAN=1`). |
| `CORS_ORIGINS` | Loopback only | Optional comma-separated extra allowed browser origins. |
| `DISABLE_WEB_TOOLS` | `false` | Set to `1` to omit `search` and `fetch_url_content` when Pocket Runner already provides them. |
| `POCKET_RUNNER_URL` | `http://127.0.0.1:8090` | Upstream Pocket Runner server URL for `code_compiler`. |
| `POCKET_RUNNER_TOKEN` | *(empty)* | Optional Bearer token for Pocket Runner over LAN. |

---

## Connecting to `OlliteRT-WebUI`

In **[OlliteRT-WebUI](https://github.com/thekosmix/OlliteRT-WebUI)** → **MCP → Import JSON**:
```json
{
  "mcpServers": {
    "desktop-docs": {
      "transport": "http",
      "url": "http://127.0.0.1:8088/mcp"
    }
  }
}
```

---

## Optional: Run as a Linux `systemd` User Service

Create `~/.config/systemd/user/go-local-mcp.service` (no `sudo` required):
```ini
[Unit]
Description=Go Local MCP Companion Server
After=network.target

[Service]
Type=simple
WorkingDirectory=%h/Documents
Environment=HOST=127.0.0.1
Environment=PORT=8088
Environment=ALLOWED_DIRS=%h/Documents
Environment=DISABLE_WEB_TOOLS=1
ExecStart=/usr/local/bin/go-local-mcp
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
```

Enable and start:
```bash
systemctl --user daemon-reload
systemctl --user enable --now go-local-mcp.service
journalctl --user -u go-local-mcp.service -f
```

---

## License

[MIT](LICENSE)

package main

import (
	"bytes"
	"crypto/subtle"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type serverConfig struct {
	BindAddr        string
	BearerToken     string
	AllowUnauthLAN  bool
	CORSOrigins     []string
	AllowedDirs     []string
	DisableWebTools bool
}

func loadServerConfig() serverConfig {
	host := strings.TrimSpace(os.Getenv("HOST"))
	if host == "" {
		host = "127.0.0.1"
	}
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8080"
	}
	bindAddr := port
	if !strings.Contains(port, ":") {
		bindAddr = net.JoinHostPort(host, port)
	}

	var corsOrigins []string
	if raw := strings.TrimSpace(os.Getenv("CORS_ORIGINS")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				corsOrigins = append(corsOrigins, p)
			}
		}
	}

	return serverConfig{
		BindAddr:        bindAddr,
		BearerToken:     strings.TrimSpace(os.Getenv("MCP_BEARER_TOKEN")),
		AllowUnauthLAN:  parseEnvBool(os.Getenv("ALLOW_UNAUTH_LAN")),
		CORSOrigins:     corsOrigins,
		AllowedDirs:     resolveAllowedDirs(),
		DisableWebTools: parseEnvBool(os.Getenv("DISABLE_WEB_TOOLS")),
	}
}

func parseEnvBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func isLoopbackBind(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isAllowedCORSOrigin(origin string, extraAllowed []string) bool {
	if origin == "" {
		return false
	}
	for _, allowed := range extraAllowed {
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func buildMCPServer(cfg serverConfig) *mcp.Server {
	serverInfo := &mcp.Implementation{
		Name:    "go-local-mcp",
		Version: "1.1.0",
	}
	server := mcp.NewServer(serverInfo, nil)

	// Always register desktop document reader (sandboxed to ALLOWED_DIRS)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "read_local_document",
		Description: "Reads local text or markdown documents inside configured ALLOWED_DIRS safely to preserve model context limits.",
	}, HandleReadFileExecution)

	if !cfg.DisableWebTools {
		mcp.AddTool(server, &mcp.Tool{
			Name:        "search",
			Description: "Queries DuckDuckGo HTML endpoint to get text search results for web lookups.",
		}, HandleSearchExecution)

		mcp.AddTool(server, &mcp.Tool{
			Name:        "fetch_url_content",
			Description: "Downloads a public http/https web page (SSRF-guarded) and strips out script, style, and HTML elements to extract raw readable text.",
		}, HandleFetchURLExecution)
	}

	mcp.AddTool(server, &mcp.Tool{
		Name:        "code_compiler",
		Description: "Executes code (go, js, c, sql, jq, py/python, php, ruby) in a strictly sandboxed Pocket Runner server (no local file access, no network, hard timeout) and returns stdout/stderr or compilation errors.",
	}, HandleCodeCompilerExecution)

	return server
}

func buildHTTPHandler(server *mcp.Server, cfg serverConfig) http.Handler {
	httpHandler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{
		Stateless: true,
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if isAllowedCORSOrigin(origin, cfg.CORSOrigins) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With, accept, mcp-protocol-version")
		w.Header().Set("Access-Control-Expose-Headers", "Content-Type, Location")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		if cfg.BearerToken != "" {
			authHeader := r.Header.Get("Authorization")
			const prefix = "Bearer "
			if !strings.HasPrefix(authHeader, prefix) {
				http.Error(w, "Unauthorized: Bearer token required", http.StatusUnauthorized)
				return
			}
			got := strings.TrimSpace(authHeader[len(prefix):])
			if subtle.ConstantTimeCompare([]byte(got), []byte(cfg.BearerToken)) != 1 {
				http.Error(w, "Unauthorized: invalid Bearer token", http.StatusUnauthorized)
				return
			}
		}

		var reqBody string
		if r.Method == http.MethodPost && r.Body != nil {
			bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
			if err == nil {
				reqBody = string(bodyBytes)
				r.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
			}
		}

		startTime := time.Now()
		httpHandler.ServeHTTP(w, r)
		duration := time.Since(startTime)

		if r.Method == http.MethodPost {
			preview := strings.TrimSpace(reqBody)
			if len(preview) > 240 {
				preview = preview[:240] + "..."
			}
			log.Printf("[MCP] %s %s (%v) body=%s", r.Method, r.URL.Path, duration, preview)
		}
	})
}

func main() {
	cfg := loadServerConfig()

	if !isLoopbackBind(cfg.BindAddr) && cfg.BearerToken == "" && !cfg.AllowUnauthLAN {
		log.Fatalf("Refusing to bind non-loopback address %s without MCP_BEARER_TOKEN (set MCP_BEARER_TOKEN or ALLOW_UNAUTH_LAN=1 to override)", cfg.BindAddr)
	}

	server := buildMCPServer(cfg)
	handler := buildHTTPHandler(server, cfg)

	log.Printf("go-local-mcp active on http://%s (allowed_dirs=%v, auth=%v, web_tools=%v)",
		cfg.BindAddr, cfg.AllowedDirs, cfg.BearerToken != "", !cfg.DisableWebTools)
	if err := http.ListenAndServe(cfg.BindAddr, handler); err != nil {
		log.Fatal(err)
	}
}

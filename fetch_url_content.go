package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxFetchBodyBytes = 2 << 20 // 2 MB
	maxFetchTextChars = 8000
	maxFetchRedirects = 5
)

var (
	reStyle  = regexp.MustCompile(`(?is)<style.*?>.*?</style>`)
	reScript = regexp.MustCompile(`(?is)<script.*?>.*?</script>`)
	reTags   = regexp.MustCompile(`<[^>]+>`)
	reSpaces = regexp.MustCompile(`\s+`)

	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
)

type FetchURLInput struct {
	URL string `json:"url" jsonschema:"The public http/https web page URL link to read and parse into clean text"`
}

type FetchURLOutput struct {
	Content string `json:"content" jsonschema:"The clean readable plain text from the webpage body"`
}

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	addr = addr.Unmap()
	if !addr.IsValid() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() ||
		cgnatPrefix.Contains(addr) {
		return true
	}
	return false
}

func validatePublicURL(rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("empty url")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("blocked scheme %q: only http and https are allowed", u.Scheme)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return nil, fmt.Errorf("url missing hostname")
	}
	if host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") {
		return nil, fmt.Errorf("blocked local/private host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		if isBlockedIP(ip) {
			return nil, fmt.Errorf("blocked private or loopback IP %q", host)
		}
	}
	return u, nil
}

func newSSRFGuardedHTTPClient() *http.Client {
	dialer := &net.Dialer{
		Timeout:   8 * time.Second,
		KeepAlive: 15 * time.Second,
	}
	transport := &http.Transport{
		Proxy: nil, // prevent proxy-based SSRF bypass
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("no IP addresses resolved for %q", host)
			}
			var allowedIP net.IP
			for _, ipAddr := range ips {
				if isBlockedIP(ipAddr.IP) {
					return nil, fmt.Errorf("SSRF blocked: %q resolved to non-public IP %s", host, ipAddr.IP.String())
				}
				if allowedIP == nil {
					allowedIP = ipAddr.IP
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(allowedIP.String(), port))
		},
	}

	return &http.Client{
		Timeout:   12 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxFetchRedirects {
				return fmt.Errorf("stopped after %d redirects", maxFetchRedirects)
			}
			if _, err := validatePublicURL(req.URL.String()); err != nil {
				return fmt.Errorf("redirect blocked: %w", err)
			}
			return nil
		},
	}
}

func extractReadableText(htmlContent string) string {
	htmlContent = reStyle.ReplaceAllString(htmlContent, " ")
	htmlContent = reScript.ReplaceAllString(htmlContent, " ")
	plainText := reTags.ReplaceAllString(htmlContent, " ")
	cleanedText := strings.TrimSpace(reSpaces.ReplaceAllString(plainText, " "))
	if len(cleanedText) > maxFetchTextChars {
		cleanedText = cleanedText[:maxFetchTextChars] + "... [Truncated]"
	}
	if cleanedText == "" {
		cleanedText = "Failed to parse text nodes out of target webpage."
	}
	return cleanedText
}

func HandleFetchURLExecution(ctx context.Context, req *mcp.CallToolRequest, input FetchURLInput) (*mcp.CallToolResult, FetchURLOutput, error) {
	parsedURL, err := validatePublicURL(input.URL)
	if err != nil {
		errMsg := fmt.Sprintf("Error: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, FetchURLOutput{Content: errMsg}, nil
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		errMsg := fmt.Sprintf("Error initializing fetch request: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, FetchURLOutput{Content: errMsg}, nil
	}
	httpReq.Header.Set("User-Agent", "go-local-mcp/1.1 (+https://github.com/thekosmix/go-local-mcp)")

	client := newSSRFGuardedHTTPClient()
	resp, err := client.Do(httpReq)
	if err != nil {
		errMsg := fmt.Sprintf("Error fetching URL: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, FetchURLOutput{Content: errMsg}, nil
	}
	if resp == nil || resp.Body == nil {
		errMsg := "Error: empty response body"
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, FetchURLOutput{Content: errMsg}, nil
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBodyBytes))
	if err != nil {
		errMsg := fmt.Sprintf("Error reading response stream: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, FetchURLOutput{Content: errMsg}, nil
	}

	cleanedText := extractReadableText(string(bodyBytes))
	toolResult := &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{
				Text: cleanedText,
			},
		},
	}
	return toolResult, FetchURLOutput{Content: cleanedText}, nil
}

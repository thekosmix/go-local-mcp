package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadLocalDocumentAllowedDirsAndTraversal(t *testing.T) {
	rootDir := t.TempDir()
	outsideDir := t.TempDir()

	allowedFile := filepath.Join(rootDir, "notes.md")
	if err := os.WriteFile(allowedFile, []byte("# Hello\nSafe document"), 0644); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("TOP SECRET"), 0644); err != nil {
		t.Fatal(err)
	}
	symlinkEscape := filepath.Join(rootDir, "escape.txt")
	if err := os.Symlink(secretFile, symlinkEscape); err != nil {
		t.Fatal(err)
	}
	binaryFile := filepath.Join(rootDir, "bin.dat")
	if err := os.WriteFile(binaryFile, []byte{0x7f, 'E', 'L', 'F', 0x00, 0x01}, 0644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ALLOWED_DIRS", rootDir)

	// 1. Relative path inside ALLOWED_DIRS succeeds
	res, out, err := HandleReadFileExecution(context.Background(), nil, ReadFileInput{FilePath: "notes.md"})
	if err != nil || res.IsError || !strings.Contains(out.Content, "Safe document") {
		t.Fatalf("expected allowed file read to succeed, err=%v isError=%v out=%q", err, res.IsError, out.Content)
	}

	// 2. Direct outside path blocked
	res, out, _ = HandleReadFileExecution(context.Background(), nil, ReadFileInput{FilePath: secretFile})
	if !res.IsError || !strings.Contains(out.Content, "outside ALLOWED_DIRS") {
		t.Fatalf("expected outside file to be blocked, isError=%v out=%q", res.IsError, out.Content)
	}

	// 3. Path traversal blocked
	relTraversal, _ := filepath.Rel(rootDir, secretFile)
	res, out, _ = HandleReadFileExecution(context.Background(), nil, ReadFileInput{FilePath: relTraversal})
	if !res.IsError || !strings.Contains(out.Content, "outside ALLOWED_DIRS") {
		t.Fatalf("expected traversal path %q to be blocked, isError=%v out=%q", relTraversal, res.IsError, out.Content)
	}

	// 4. Symlink escape blocked
	res, out, _ = HandleReadFileExecution(context.Background(), nil, ReadFileInput{FilePath: symlinkEscape})
	if !res.IsError || !strings.Contains(out.Content, "outside ALLOWED_DIRS") {
		t.Fatalf("expected symlink escape to be blocked, isError=%v out=%q", res.IsError, out.Content)
	}

	// 5. Binary file rejected
	res, out, _ = HandleReadFileExecution(context.Background(), nil, ReadFileInput{FilePath: binaryFile})
	if !res.IsError || !strings.Contains(out.Content, "binary") {
		t.Fatalf("expected binary file to be rejected, isError=%v out=%q", res.IsError, out.Content)
	}

	// 6. Directory rejected
	res, out, _ = HandleReadFileExecution(context.Background(), nil, ReadFileInput{FilePath: rootDir})
	if !res.IsError {
		t.Fatalf("expected directory read to be rejected, out=%q", out.Content)
	}
}

func TestFetchURLContentSSRFGuard(t *testing.T) {
	blockedURLs := []string{
		"",
		"file:///etc/passwd",
		"ftp://example.com/file",
		"http://localhost:8080/secret",
		"http://sub.localhost/test",
		"http://printer.local/",
		"http://127.0.0.1:8090/health",
		"http://192.168.1.1/admin",
		"http://10.0.0.1/",
		"http://172.16.0.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1/",
		"http://[::1]:8080/",
		"http://[::ffff:127.0.0.1]/",
	}

	for _, u := range blockedURLs {
		res, out, err := HandleFetchURLExecution(context.Background(), nil, FetchURLInput{URL: u})
		if err != nil {
			t.Fatalf("unexpected hard error for %q: %v", u, err)
		}
		if !res.IsError {
			t.Fatalf("expected SSRF guard to block %q, but succeeded with %q", u, out.Content)
		}
	}

	if _, err := validatePublicURL("https://example.com/docs"); err != nil {
		t.Fatalf("expected public https URL to pass validation, got: %v", err)
	}

	got := extractReadableText("<html><style>body{color:red}</style><script>alert(1)</script><body><h1>Hi</h1><p>World</p></body></html>")
	if got != "Hi World" {
		t.Fatalf("unexpected cleaned HTML text: %q", got)
	}
}

func TestHTTPAuthAndCORS(t *testing.T) {
	cfg := serverConfig{
		BindAddr:    "127.0.0.1:8080",
		BearerToken: "super-secret-token",
		CORSOrigins: []string{"https://trusted.example"},
	}
	handler := buildHTTPHandler(buildMCPServer(cfg), cfg)

	// 1. Missing Bearer token -> 401
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("expected untrusted origin to have no ACAO header, got %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}

	// 2. Loopback origin + valid Bearer token -> allowed
	req2 := httptest.NewRequest(http.MethodOptions, "/", nil)
	req2.Header.Set("Origin", "http://127.0.0.1:8080")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || rec2.Header().Get("Access-Control-Allow-Origin") != "http://127.0.0.1:8080" {
		t.Fatalf("expected loopback CORS preflight to succeed, code=%d acao=%q", rec2.Code, rec2.Header().Get("Access-Control-Allow-Origin"))
	}

	// 3. Explicit CORS_ORIGINS allowed
	if !isAllowedCORSOrigin("https://trusted.example", cfg.CORSOrigins) {
		t.Fatalf("expected configured CORS origin to be allowed")
	}

	// 4. Loopback bind detection
	if !isLoopbackBind("127.0.0.1:8080") || !isLoopbackBind("localhost:8080") || !isLoopbackBind("[::1]:8080") {
		t.Fatalf("expected loopback bind addresses to return true")
	}
	if isLoopbackBind("0.0.0.0:8080") || isLoopbackBind(":8080") {
		t.Fatalf("expected wildcard bind addresses to return false")
	}
}

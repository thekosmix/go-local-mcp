package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type CodeCompilerInput struct {
	Language  string `json:"language" jsonschema:"The programming language to execute (e.g. go, js, c, sql, jq, py, php, ruby)"`
	Code      string `json:"code" jsonschema:"The complete, runnable source code (or SQL/jq query) to compile and run inside the sandbox"`
	Input     string `json:"input,omitempty" jsonschema:"Optional stdin input to provide to the program during execution"`
	Stdin     string `json:"stdin,omitempty" jsonschema:"Alias for input: optional stdin text to provide to the program"`
	TimeoutMs int    `json:"timeout_ms,omitempty" jsonschema:"Optional timeout in milliseconds (default 8000, max 15000)"`
}

type CodeCompilerOutput struct {
	Output     string `json:"output" jsonschema:"The stdout/stderr output or error messages from compilation and execution"`
	ExitCode   int    `json:"exit_code" jsonschema:"Process exit code (0 on success)"`
	DurationMs int64  `json:"duration_ms" jsonschema:"Execution duration in milliseconds"`
	TimedOut   bool   `json:"timed_out" jsonschema:"True if execution exceeded its timeout"`
}

type pocketRunnerRequest struct {
	Language  string `json:"language"`
	Code      string `json:"code"`
	Stdin     string `json:"stdin,omitempty"`
	TimeoutMs int    `json:"timeout_ms,omitempty"`
}

type pocketRunnerResponse struct {
	Language   string `json:"language"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Output     string `json:"output"`
	ExitCode   int    `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	TimedOut   bool   `json:"timed_out"`
	Truncated  bool   `json:"truncated"`
	Error      string `json:"error,omitempty"`
}

func normalizeLanguage(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	switch lang {
	case "python", "python3", "py":
		return "py"
	case "golang", "go":
		return "go"
	case "javascript", "js", "node", "nodejs", "ecmascript":
		return "js"
	case "c", "c99", "c11", "ansi-c":
		return "c"
	case "php", "php8":
		return "php"
	case "rb", "ruby":
		return "ruby"
	case "sql", "sqlite", "sqlite3":
		return "sql"
	case "jq":
		return "jq"
	case "c++", "cpp", "cc", "cxx":
		return "cpp"
	case "wasm", "wasi":
		return "wasm"
	default:
		return lang
	}
}

func pocketRunnerEndpoint() string {
	base := strings.TrimSpace(os.Getenv("POCKET_RUNNER_URL"))
	if base == "" {
		base = "http://127.0.0.1:8090"
	}
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/v1/run") {
		return base
	}
	return base + "/v1/run"
}

func HandleCodeCompilerExecution(ctx context.Context, req *mcp.CallToolRequest, input CodeCompilerInput) (*mcp.CallToolResult, CodeCompilerOutput, error) {
	if strings.TrimSpace(input.Language) == "" {
		errMsg := "Error: language field is required"
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, CodeCompilerOutput{Output: errMsg, ExitCode: 1}, nil
	}
	if strings.TrimSpace(input.Code) == "" {
		errMsg := "Error: code field is required"
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, CodeCompilerOutput{Output: errMsg, ExitCode: 1}, nil
	}

	lang := normalizeLanguage(input.Language)
	stdinText := input.Input
	if stdinText == "" {
		stdinText = input.Stdin
	}
	payload := pocketRunnerRequest{
		Language:  lang,
		Code:      input.Code,
		Stdin:     stdinText,
		TimeoutMs: input.TimeoutMs,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		errMsg := fmt.Sprintf("Error encoding request: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, CodeCompilerOutput{Output: errMsg, ExitCode: 1}, nil
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	apiURL := pocketRunnerEndpoint()
	httpReq, err := http.NewRequestWithContext(fetchCtx, http.MethodPost, apiURL, bytes.NewReader(bodyBytes))
	if err != nil {
		errMsg := fmt.Sprintf("Error creating request to %s: %v", apiURL, err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, CodeCompilerOutput{Output: errMsg, ExitCode: 1}, nil
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if tok := strings.TrimSpace(os.Getenv("POCKET_RUNNER_TOKEN")); tok != "" {
		httpReq.Header.Set("Authorization", "Bearer "+tok)
	}

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		errMsg := fmt.Sprintf("Error connecting to pocket-runner at %s: %v", apiURL, err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, CodeCompilerOutput{Output: errMsg, ExitCode: 1}, nil
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		errMsg := fmt.Sprintf("Error reading pocket-runner response: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, CodeCompilerOutput{Output: errMsg, ExitCode: 1}, nil
	}

	if resp.StatusCode != http.StatusOK {
		errMsg := fmt.Sprintf("pocket-runner returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, CodeCompilerOutput{Output: errMsg, ExitCode: 1}, nil
	}

	var runResp pocketRunnerResponse
	if err := json.Unmarshal(respBytes, &runResp); err != nil {
		errMsg := fmt.Sprintf("Error decoding pocket-runner JSON: %v (raw: %s)", err, string(respBytes))
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, CodeCompilerOutput{Output: errMsg, ExitCode: 1}, nil
	}

	outputText := runResp.Output
	if outputText == "" {
		switch {
		case runResp.Stdout != "":
			outputText = runResp.Stdout
		case runResp.Stderr != "":
			outputText = runResp.Stderr
		case runResp.Error != "":
			outputText = runResp.Error
		default:
			outputText = fmt.Sprintf("(no output, exit_code=%d)", runResp.ExitCode)
		}
	}

	out := CodeCompilerOutput{
		Output:     outputText,
		ExitCode:   runResp.ExitCode,
		DurationMs: runResp.DurationMs,
		TimedOut:   runResp.TimedOut,
	}

	return &mcp.CallToolResult{
		IsError: runResp.ExitCode != 0,
		Content: []mcp.Content{&mcp.TextContent{Text: outputText}},
	}, out, nil
}

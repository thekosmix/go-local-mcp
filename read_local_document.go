package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxLocalDocBytes = 15000

type ReadFileInput struct {
	FilePath string `json:"file_path" jsonschema:"Path to a local text or markdown file inside ALLOWED_DIRS (relative paths resolve against the first allowed directory)"`
}

type ReadFileOutput struct {
	Content string `json:"content" jsonschema:"The chunked text content extracted from the file"`
}

func resolveAllowedDirs() []string {
	raw := strings.TrimSpace(os.Getenv("ALLOWED_DIRS"))
	var candidates []string
	if raw != "" {
		// Support OS path list separator (':' on Unix, ';' on Windows) or commas
		if strings.Contains(raw, string(os.PathListSeparator)) {
			candidates = filepath.SplitList(raw)
		} else if strings.Contains(raw, ",") {
			candidates = strings.Split(raw, ",")
		} else {
			candidates = []string{raw}
		}
	} else if cwd, err := os.Getwd(); err == nil && cwd != "" {
		candidates = []string{cwd}
	}

	var roots []string
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			abs = resolved
		}
		roots = append(roots, filepath.Clean(abs))
	}
	return roots
}

func isPathWithinRoot(targetPath, rootDir string) bool {
	rel, err := filepath.Rel(rootDir, targetPath)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func resolveSafeLocalPath(requested string, allowedDirs []string) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return "", fmt.Errorf("file_path is required")
	}
	if len(allowedDirs) == 0 {
		return "", fmt.Errorf("no ALLOWED_DIRS configured")
	}

	candidate := requested
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(allowedDirs[0], candidate)
	}
	absPath, err := filepath.Abs(candidate)
	if err != nil {
		return "", fmt.Errorf("invalid path: %w", err)
	}
	resolvedPath, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "", fmt.Errorf("cannot access file: %w", err)
	}
	resolvedPath = filepath.Clean(resolvedPath)

	for _, root := range allowedDirs {
		if isPathWithinRoot(resolvedPath, root) {
			return resolvedPath, nil
		}
	}
	return "", fmt.Errorf("access denied: path %q is outside ALLOWED_DIRS", requested)
}

func HandleReadFileExecution(ctx context.Context, req *mcp.CallToolRequest, input ReadFileInput) (*mcp.CallToolResult, ReadFileOutput, error) {
	allowedDirs := resolveAllowedDirs()
	safePath, err := resolveSafeLocalPath(input.FilePath, allowedDirs)
	if err != nil {
		errMsg := fmt.Sprintf("Error: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, ReadFileOutput{Content: errMsg}, nil
	}

	info, err := os.Stat(safePath)
	if err != nil {
		errMsg := fmt.Sprintf("Error inspecting local file: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, ReadFileOutput{Content: errMsg}, nil
	}
	if !info.Mode().IsRegular() {
		errMsg := "Error: target path is not a regular readable file"
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, ReadFileOutput{Content: errMsg}, nil
	}

	file, err := os.Open(safePath)
	if err != nil {
		errMsg := fmt.Sprintf("Error opening local file: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, ReadFileOutput{Content: errMsg}, nil
	}
	defer file.Close()

	contentBytes, err := io.ReadAll(io.LimitReader(file, maxLocalDocBytes+1))
	if err != nil {
		errMsg := fmt.Sprintf("Error reading local file: %v", err)
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, ReadFileOutput{Content: errMsg}, nil
	}

	sampleLen := len(contentBytes)
	if sampleLen > 512 {
		sampleLen = 512
	}
	if bytes.IndexByte(contentBytes[:sampleLen], 0) != -1 {
		errMsg := "Error: binary files are not supported by read_local_document"
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: errMsg}},
		}, ReadFileOutput{Content: errMsg}, nil
	}

	truncated := len(contentBytes) > maxLocalDocBytes
	if truncated {
		contentBytes = contentBytes[:maxLocalDocBytes]
	}

	outputText := string(contentBytes)
	if truncated {
		outputText += "\n\n[!!! SYSTEM NOTICE: Text truncated by MCP layer to preserve token limits !!!]"
	}

	toolResult := &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{
				Text: outputText,
			},
		},
	}
	return toolResult, ReadFileOutput{Content: outputText}, nil
}

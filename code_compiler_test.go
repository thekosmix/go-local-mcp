package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandleCodeCompilerExecutionSuccessAndAuth(t *testing.T) {
	var gotAuth string
	var gotReq pocketRunnerRequest

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/run" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		_ = json.NewEncoder(w).Encode(pocketRunnerResponse{
			Language:   gotReq.Language,
			Stdout:     "42\n",
			Output:     "42\n",
			ExitCode:   0,
			DurationMs: 18,
		})
	}))
	defer ts.Close()

	t.Setenv("POCKET_RUNNER_URL", ts.URL)
	t.Setenv("POCKET_RUNNER_TOKEN", "my-lan-token")

	res, out, err := HandleCodeCompilerExecution(context.Background(), nil, CodeCompilerInput{
		Language: "python3",
		Code:     "print(6*7)",
		Input:    "ignored",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected IsError=false, got true: %+v", out)
	}
	if gotAuth != "Bearer my-lan-token" {
		t.Fatalf("expected Bearer header, got %q", gotAuth)
	}
	if gotReq.Language != "py" {
		t.Fatalf("expected normalized language 'py', got %q", gotReq.Language)
	}
	if strings.TrimSpace(out.Output) != "42" || out.ExitCode != 0 {
		t.Fatalf("unexpected output: %+v", out)
	}
}

func TestHandleCodeCompilerExecutionTimeoutError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(pocketRunnerResponse{
			Language:   "go",
			Stderr:     "execution timed out after 1000ms",
			Output:     "execution timed out after 1000ms",
			ExitCode:   124,
			DurationMs: 1005,
			TimedOut:   true,
		})
	}))
	defer ts.Close()

	t.Setenv("POCKET_RUNNER_URL", ts.URL)
	t.Setenv("POCKET_RUNNER_TOKEN", "")

	res, out, err := HandleCodeCompilerExecution(context.Background(), nil, CodeCompilerInput{
		Language:  "golang",
		Code:      "package main; func main(){ for {} }",
		TimeoutMs: 1000,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.IsError || !out.TimedOut || out.ExitCode != 124 {
		t.Fatalf("expected timeout error result, got isError=%v out=%+v", res.IsError, out)
	}
}

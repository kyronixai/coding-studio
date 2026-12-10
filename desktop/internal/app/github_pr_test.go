package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestParseGitHubRepo(t *testing.T) {
	cases := []struct {
		url   string
		owner string
		repo  string
	}{
		{"https://github.com/kyronixai/coding-studio.git", "kyronixai", "coding-studio"},
		{"https://github.com/kyronixai/coding-studio", "kyronixai", "coding-studio"},
		{"git@github.com:kyronixai/coding-studio.git", "kyronixai", "coding-studio"},
	}

	for _, tc := range cases {
		owner, repo, err := parseGitHubRepo(tc.url)
		if err != nil {
			t.Fatalf("parseGitHubRepo(%q) failed: %v", tc.url, err)
		}
		if owner != tc.owner || repo != tc.repo {
			t.Fatalf("parseGitHubRepo(%q) = (%q, %q), want (%q, %q)", tc.url, owner, repo, tc.owner, tc.repo)
		}
	}
}

func TestHandleRaisePullRequest(t *testing.T) {
	var gotAuth string
	var gotBody map[string]any

	prevClient := gitHubHTTPClient
	gitHubHTTPClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/repos/kyronixai/coding-studio/pulls" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			gotAuth = r.Header.Get("Authorization")
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode body: %v", err)
			}
			return &http.Response{
				StatusCode: http.StatusCreated,
				Body:       io.NopCloser(strings.NewReader(`{"number":42,"html_url":"https://github.com/kyronixai/coding-studio/pull/42","state":"open"}`)),
				Header:     make(http.Header),
			}, nil
		}),
	}
	defer func() { gitHubHTTPClient = prevClient }()

	handler := handleRaisePullRequest(t.TempDir())

	if _, err := handler(context.Background(), map[string]string{}); err == nil {
		t.Fatal("expected error when title is missing")
	}

	out, err := handler(context.Background(), map[string]string{
		"title": "Add GitHub PR tool",
		"body":  "Implements raise_pull_request",
		"repo":  "kyronixai/coding-studio",
		"head":  "feat/github-pr",
		"base":  "main",
		"token": "ghp_test_token",
	})
	if err != nil {
		t.Fatalf("handleRaisePullRequest failed: %v", err)
	}
	if gotAuth != "Bearer ghp_test_token" {
		t.Fatalf("got auth %q, want Bearer ghp_test_token", gotAuth)
	}
	if gotBody["title"] != "Add GitHub PR tool" || gotBody["head"] != "feat/github-pr" || gotBody["base"] != "main" {
		t.Fatalf("unexpected request body: %#v", gotBody)
	}
	if !strings.Contains(out, "https://github.com/kyronixai/coding-studio/pull/42") {
		t.Fatalf("unexpected output: %q", out)
	}
}

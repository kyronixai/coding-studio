package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/kyronixai/executor-go"
)

var (
	gitHubAPIBaseURL = "https://api.github.com"
	gitHubHTTPClient = &http.Client{Timeout: 30 * time.Second}
)

var githubRemoteRegex = regexp.MustCompile(`github\.com[:/]([^/\s]+)/([^/\s]+?)(?:\.git)?$`)

func (s *StudioService) registerCustomTools(execInst *executor.KyronixExecutor, workspaceDir string) {
	if execInst == nil {
		return
	}
	handler := handleRaisePullRequestWithToken(workspaceDir, s.getGitHubToken)
	execInst.Register("raise_pull_request", handler)
	execInst.Register("use:raise_pull_request", handler)
}

func parseGitHubRepo(remoteURL string) (string, string, error) {
	trimmed := strings.TrimSpace(remoteURL)
	matches := githubRemoteRegex.FindStringSubmatch(trimmed)
	if len(matches) != 3 {
		return "", "", fmt.Errorf("could not parse GitHub owner/repo from remote URL %q", trimmed)
	}
	return matches[1], matches[2], nil
}

func runGitCommand(ctx context.Context, dir string, args ...string) (string, error) {
	cmdArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", cmdArgs...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func resolveGitHubToken(ctx context.Context, explicit string) string {
	if tok := strings.TrimSpace(explicit); tok != "" {
		return tok
	}
	if tok := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); tok != "" {
		return tok
	}
	if tok := strings.TrimSpace(os.Getenv("GH_TOKEN")); tok != "" {
		return tok
	}
	if runtime.GOOS == "windows" {
		for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
			if tok := readWindowsUserEnv(ctx, name); tok != "" {
				return tok
			}
		}
	}
	cmd := exec.CommandContext(ctx, "gh", "auth", "token")
	if out, err := cmd.Output(); err == nil {
		if tok := strings.TrimSpace(string(out)); tok != "" {
			return tok
		}
	}
	return ""
}

func readWindowsUserEnv(ctx context.Context, name string) string {
	cmd := exec.CommandContext(ctx, "reg", "query", `HKCU\Environment`, "/v", name)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && strings.EqualFold(fields[0], name) {
			return strings.TrimSpace(strings.Join(fields[2:], " "))
		}
	}
	return ""
}

func handleRaisePullRequest(workspaceDir string) executor.ToolHandler {
	return handleRaisePullRequestWithToken(workspaceDir, nil)
}

func handleRaisePullRequestWithToken(workspaceDir string, tokenFn func() string) executor.ToolHandler {
	return func(ctx context.Context, args map[string]string) (string, error) {
		title := strings.TrimSpace(args["title"])
		if title == "" {
			return "", fmt.Errorf("title is required to raise a pull request")
		}

		cwd := strings.TrimSpace(args["cwd"])
		if cwd == "" {
			cwd = workspaceDir
		}

		ownerRepo := strings.TrimSpace(args["repo"])
		var owner, repo string
		if ownerRepo != "" {
			parts := strings.Split(ownerRepo, "/")
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				return "", fmt.Errorf("repo must be in 'owner/repo' format, got %q", ownerRepo)
			}
			owner, repo = parts[0], parts[1]
		} else {
			remoteURL, err := runGitCommand(ctx, cwd, "remote", "get-url", "origin")
			if err != nil {
				return "", fmt.Errorf("failed to detect git origin remote: %w (pass repo='owner/repo')", err)
			}
			owner, repo, err = parseGitHubRepo(remoteURL)
			if err != nil {
				return "", err
			}
		}

		head := strings.TrimSpace(args["head"])
		if head == "" {
			branch, err := runGitCommand(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
			if err != nil || branch == "" || branch == "HEAD" {
				return "", fmt.Errorf("failed to detect current git branch (pass head='<branch>')")
			}
			head = branch
		}

		base := strings.TrimSpace(args["base"])
		if base == "" {
			if ref, err := runGitCommand(ctx, cwd, "symbolic-ref", "refs/remotes/origin/HEAD"); err == nil {
				base = strings.TrimPrefix(ref, "refs/remotes/origin/")
			}
			if base == "" {
				base = "main"
			}
		}

		explicitToken := args["token"]
		if strings.TrimSpace(explicitToken) == "" && tokenFn != nil {
			explicitToken = tokenFn()
		}
		token := resolveGitHubToken(ctx, explicitToken)
		if token == "" {
			return "", fmt.Errorf("GitHub token not found: set GITHUB_TOKEN or GH_TOKEN, or authenticate with 'gh auth login'")
		}

		payload := map[string]any{
			"title": title,
			"body":  args["body"],
			"head":  head,
			"base":  base,
			"draft": strings.EqualFold(strings.TrimSpace(args["draft"]), "true"),
		}
		rawBody, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}

		endpoint := fmt.Sprintf("%s/repos/%s/%s/pulls", strings.TrimRight(gitHubAPIBaseURL, "/"), owner, repo)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

		resp, err := gitHubHTTPClient.Do(req)
		if err != nil {
			return "", fmt.Errorf("GitHub API request failed: %w", err)
		}
		defer resp.Body.Close()

		respBytes, _ := io.ReadAll(resp.Body)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("GitHub API error (%d): %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
		}

		var prResp struct {
			Number  int    `json:"number"`
			HTMLURL string `json:"html_url"`
			State   string `json:"state"`
			Title   string `json:"title"`
		}
		if err := json.Unmarshal(respBytes, &prResp); err != nil {
			return string(respBytes), nil
		}

		return fmt.Sprintf("Pull request #%d created (%s -> %s): %s", prResp.Number, head, base, prResp.HTMLURL), nil
	}
}

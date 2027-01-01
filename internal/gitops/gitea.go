package gitops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	branch        = "main"
	attempts      = 3
	commitsSearch = 50
	largestBody   = 4 << 20
	trailer       = "Release-Check: "
)

var (
	// ErrOtherVersion means that Git no longer asks for the version that would be undone.
	ErrOtherVersion = errors.New("Git already asks for another version")
	// ErrRefused means that trying again only helps after a person corrects something.
	ErrRefused = errors.New("Git refused the return")

	errChanged = errors.New("the file changed at the same moment")

	repositoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	imageLine      = regexp.MustCompile(`(?m)^image:[ \t]*(\S+)[ \t]*\r?$`)
)

type Return struct {
	File        string
	From        string
	To          string
	Title       string
	Explanation string
	Check       string
}

type Gitea struct {
	address   string
	tokenFile string
	client    *http.Client
}

func NewGitea(address, repository, tokenFile string, timeout time.Duration) (*Gitea, error) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" {
		return nil, errors.New("the address of Git must be like http://address:port")
	}
	if !repositoryName.MatchString(repository) {
		return nil, errors.New("the repository must be like owner/name")
	}
	return &Gitea{
		address:   strings.TrimRight(address, "/") + "/api/v1/repos/" + repository,
		tokenFile: tokenFile,
		client:    &http.Client{Timeout: timeout},
	}, nil
}

// Return answers the commit that undid the version, even when an earlier attempt made it.
func (g *Gitea) Return(ctx context.Context, change Return) (string, error) {
	for range attempts {
		file, err := g.read(ctx, change.File)
		if err != nil {
			return "", err
		}
		lines := imageLine.FindAllSubmatchIndex(file.Content, -1)
		if len(lines) != 1 {
			return "", fmt.Errorf("%w: %s has %d lines with an image instead of one", ErrRefused, change.File, len(lines))
		}
		start, end := lines[0][2], lines[0][3]
		if string(file.Content[start:end]) != change.From {
			return g.madeBefore(ctx, change)
		}
		changed := slices.Concat(file.Content[:start], []byte(change.To), file.Content[end:])
		commit, err := g.write(ctx, change, file.SHA, changed)
		if !errors.Is(err, errChanged) {
			return commit, err
		}
	}
	return "", errChanged
}

func (g *Gitea) madeBefore(ctx context.Context, change Return) (string, error) {
	commit, err := g.Find(ctx, change.File, change.Check)
	if err == nil && commit == "" {
		err = ErrOtherVersion
	}
	return commit, err
}

// Find answers an empty text when no commit carries the check.
func (g *Gitea) Find(ctx context.Context, file, check string) (string, error) {
	query := url.Values{"sha": {branch}, "path": {file}, "limit": {fmt.Sprint(commitsSearch)}, "stat": {"false"}, "files": {"false"}, "verification": {"false"}}
	var commits []struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	if _, err := g.call(ctx, http.MethodGet, "/commits?"+query.Encode(), nil, &commits); err != nil {
		return "", err
	}
	for _, commit := range commits {
		if slices.Contains(strings.Split(commit.Commit.Message, "\n"), trailer+check) {
			return commit.SHA, nil
		}
	}
	return "", nil
}

type storedFile struct {
	SHA     string `json:"sha"`
	Content []byte `json:"content"`
}

func (g *Gitea) read(ctx context.Context, file string) (storedFile, error) {
	var stored storedFile
	_, err := g.call(ctx, http.MethodGet, contentsOf(file)+"?ref="+branch, nil, &stored)
	return stored, err
}

func (g *Gitea) write(ctx context.Context, change Return, sha string, content []byte) (string, error) {
	message := fmt.Sprintf("%s\n\n%s\n\n%s%s\n", oneLine(change.Title), oneLine(change.Explanation), trailer, change.Check)
	var answer struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	status, err := g.call(ctx, http.MethodPut, contentsOf(change.File), map[string]any{
		"branch": branch, "sha": sha, "content": content, "message": message,
	}, &answer)
	if status == http.StatusConflict || status == http.StatusUnprocessableEntity {
		return "", errChanged
	}
	if err == nil && answer.Commit.SHA == "" {
		err = errors.New("Git accepted the return without saying the commit")
	}
	return answer.Commit.SHA, err
}

func (g *Gitea) call(ctx context.Context, method, path string, body, answer any) (int, error) {
	token, err := os.ReadFile(g.tokenFile)
	if err != nil || len(bytes.TrimSpace(token)) == 0 {
		return 0, fmt.Errorf("%w: the controller has no token", ErrRefused)
	}
	sent, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	request, err := http.NewRequestWithContext(ctx, method, g.address+path, bytes.NewReader(sent))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Authorization", "token "+string(bytes.TrimSpace(token)))
	request.Header.Set("Content-Type", "application/json")
	response, err := g.client.Do(request)
	if err != nil {
		return 0, fmt.Errorf("Git did not answer: %w", err)
	}
	defer response.Body.Close()
	received, err := io.ReadAll(io.LimitReader(response.Body, largestBody))
	if err != nil {
		return 0, fmt.Errorf("the answer of Git was interrupted: %w", err)
	}

	switch status := response.StatusCode; {
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound:
		return status, fmt.Errorf("%w: answer %d, %s", ErrRefused, status, explanation(received))
	case status >= 300:
		return status, fmt.Errorf("Git answered %d, %s", status, explanation(received))
	}
	if err := json.Unmarshal(received, answer); err != nil {
		return response.StatusCode, errors.New("Git answered something that is not JSON")
	}
	return response.StatusCode, nil
}

func contentsOf(file string) string {
	return "/contents/" + (&url.URL{Path: file}).EscapedPath()
}

func explanation(body []byte) string {
	var answer struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &answer) != nil || answer.Message == "" {
		return "without an explanation"
	}
	return oneLine(answer.Message)
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

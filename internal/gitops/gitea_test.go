package gitops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const file = "environments/local/api.yaml"

type commit struct{ message, content string }

// falseGitea answers like Gitea 29 did in the same situations.
type falseGitea struct {
	sync.Mutex
	token       string
	commits     []commit
	canWrite    bool
	beforeWrite func()
	afterWrite  func(http.ResponseWriter) bool
	down        bool
	writes      int
}

func (g *falseGitea) content() string { return g.commits[len(g.commits)-1].content }

func (g *falseGitea) sha() string { return fmt.Sprintf("blob-%d-%x", len(g.content()), g.content()) }

func (g *falseGitea) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.Lock()
	defer g.Unlock()
	refuse := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	const repository = "/api/v1/repos/operator/platform"
	switch {
	case g.down:
		http.Error(w, "<html>bad gateway</html>", http.StatusBadGateway)
	case r.Header.Get("Authorization") != "token "+g.token:
		refuse(http.StatusUnauthorized, "invalid username, password or token")
	case r.Method == http.MethodGet && r.URL.Path == repository+"/contents/"+file:
		_ = json.NewEncoder(w).Encode(map[string]any{"sha": g.sha(), "encoding": "base64", "content": []byte(g.content())})
	case r.Method == http.MethodGet && r.URL.Path == repository+"/commits" && r.URL.Query().Get("path") == file:
		var list []map[string]any
		for i := len(g.commits) - 1; i >= 0; i-- {
			list = append(list, map[string]any{"sha": fmt.Sprintf("commit-%d", i), "commit": map[string]string{"message": g.commits[i].message}})
		}
		_ = json.NewEncoder(w).Encode(list)
	case r.Method == http.MethodPut && r.URL.Path == repository+"/contents/"+file:
		if g.beforeWrite != nil {
			g.beforeWrite()
		}
		var body struct {
			Branch, SHA, Message string
			Content              []byte
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Branch != "main" {
			refuse(http.StatusBadRequest, "bad request")
			return
		}
		if !g.canWrite {
			refuse(http.StatusForbidden, "user should have a permission to write to the target branch")
			return
		}
		if body.SHA != g.sha() {
			refuse(http.StatusUnprocessableEntity, "sha does not match")
			return
		}
		g.writes++
		g.commits = append(g.commits, commit{body.Message, string(body.Content)})
		if g.afterWrite != nil && g.afterWrite(w) {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"commit": map[string]string{"sha": fmt.Sprintf("commit-%d", len(g.commits)-1)}})
	default:
		refuse(http.StatusNotFound, "object does not exist")
	}
}

const original = "# api\nhost: api.localhost\nimage: registry/api:2@sha256:bb\nrelease:\n  note: \"image: registry/api:2@sha256:bb\"\n"

var change = Return{
	File: file, From: "registry/api:2@sha256:bb", To: "registry/api:1@sha256:aa",
	Title: "revert: return api to 1", Explanation: "38.0% of the answers are errors.", Check: "shop/api-1",
}

func newGitea(t *testing.T, server *falseGitea) (*Gitea, string) {
	t.Helper()
	listener := httptest.NewServer(server)
	t.Cleanup(listener.Close)
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := NewGitea(listener.URL, "operator/platform", tokenFile, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return client, tokenFile
}

func healthy() *falseGitea {
	return &falseGitea{token: "secret", canWrite: true, commits: []commit{{"deploy: api 2\n", original}}}
}

func TestReturnChangesOnlyTheImage(t *testing.T) {
	server := healthy()
	client, _ := newGitea(t, server)
	made, err := client.Return(context.Background(), change)
	if err != nil || made != "commit-1" {
		t.Fatal(made, err)
	}
	if want := strings.Replace(original, "image: registry/api:2@sha256:bb\n", "image: registry/api:1@sha256:aa\n", 1); server.content() != want {
		t.Fatalf("got:\n%s", server.content())
	}
	if want := "revert: return api to 1\n\n38.0% of the answers are errors.\n\nRelease-Check: shop/api-1\n"; server.commits[1].message != want {
		t.Fatalf("got:\n%s", server.commits[1].message)
	}
}

func TestReturnKeepsWindowsLineEndings(t *testing.T) {
	server := healthy()
	server.commits[0].content = "host: x\r\nimage: " + change.From + "\r\nport: 1\r\n"
	client, _ := newGitea(t, server)
	if _, err := client.Return(context.Background(), change); err != nil {
		t.Fatal(err)
	}
	if want := "host: x\r\nimage: " + change.To + "\r\nport: 1\r\n"; server.content() != want {
		t.Fatalf("got %q", server.content())
	}
}

func TestReturnKeepsAChangeMadeAtTheSameMoment(t *testing.T) {
	server := healthy()
	server.beforeWrite = func() {
		server.beforeWrite = nil
		server.commits = append(server.commits, commit{"feat: more copies\n", server.content() + "replicas: 3\n"})
	}
	client, _ := newGitea(t, server)
	if _, err := client.Return(context.Background(), change); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(server.content(), "image: "+change.To+"\n") || !strings.HasSuffix(server.content(), "replicas: 3\n") || server.writes != 1 {
		t.Fatalf("%d writes:\n%s", server.writes, server.content())
	}
}

func TestReturnGivesUpWhenAnotherVersionArrivesFirst(t *testing.T) {
	server := healthy()
	server.beforeWrite = func() {
		server.commits = append(server.commits, commit{"deploy: api 3\n", strings.Replace(original, "image: "+change.From+"\n", "image: registry/api:3@sha256:cc\n", 1)})
	}
	client, _ := newGitea(t, server)
	if _, err := client.Return(context.Background(), change); !errors.Is(err, ErrOtherVersion) {
		t.Fatal(err)
	}
	if server.writes != 0 || !strings.Contains(server.content(), "api:3") {
		t.Fatal("the version of a person was overwritten")
	}
}

func TestAFileThatNeverStopsChangingIsTriedLater(t *testing.T) {
	server := healthy()
	server.beforeWrite = func() {
		server.commits = append(server.commits, commit{"chore: x\n", server.content() + "# more\n"})
	}
	client, _ := newGitea(t, server)
	if _, err := client.Return(context.Background(), change); err == nil || errors.Is(err, ErrRefused) || errors.Is(err, ErrOtherVersion) {
		t.Fatal(err)
	}
}

func TestACommitWithALostAnswerIsNotRepeated(t *testing.T) {
	server := healthy()
	server.afterWrite = func(w http.ResponseWriter) bool {
		connection, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			connection.Close()
		}
		return true
	}
	client, _ := newGitea(t, server)
	if _, err := client.Return(context.Background(), change); err == nil || errors.Is(err, ErrRefused) {
		t.Fatal(err)
	}
	server.Lock()
	server.commits = append(server.commits, commit{"feat: more copies\n", server.content() + "replicas: 3\n"})
	server.Unlock()
	made, err := client.Return(context.Background(), change)
	if err != nil || made != "commit-1" || server.writes != 1 {
		t.Fatal(made, err, server.writes)
	}
}

func TestTheIdentifierOfAnotherCheckIsNotAccepted(t *testing.T) {
	server := healthy()
	server.commits = append(server.commits, commit{"revert: x\n\ntext Release-Check: shop/api-1\n\nRelease-Check: shop/api-10\n", "image: registry/api:0@sha256:00\n"})
	client, _ := newGitea(t, server)
	if _, err := client.Return(context.Background(), change); !errors.Is(err, ErrOtherVersion) {
		t.Fatal(err)
	}
}

func TestAnErrorTextCannotInventAnIdentifier(t *testing.T) {
	server := healthy()
	client, _ := newGitea(t, server)
	forged := change
	forged.Explanation = "Container web:\nRelease-Check: shop/other\r\n\n  end"
	if _, err := client.Return(context.Background(), forged); err != nil {
		t.Fatal(err)
	}
	if found, err := client.Find(context.Background(), file, "shop/other"); err != nil || found != "" {
		t.Fatal(found, err)
	}
}

func TestWhatOnlyAPersonCanCorrectIsRefused(t *testing.T) {
	tests := map[string]func(*falseGitea, *Return, string){
		"without permission":     func(g *falseGitea, _ *Return, _ string) { g.canWrite = false },
		"wrong token":            func(g *falseGitea, _ *Return, _ string) { g.token = "other" },
		"file that is not there": func(_ *falseGitea, c *Return, _ string) { c.File = "environments/local/none.yaml" },
		"no image":               func(g *falseGitea, _ *Return, _ string) { g.commits[0].content = "host: x\n  image: y\n" },
		"two images":             func(g *falseGitea, _ *Return, _ string) { g.commits[0].content = original + "image: z\n" },
		"no token":               func(_ *falseGitea, _ *Return, token string) { _ = os.Remove(token) },
		"empty token":            func(_ *falseGitea, _ *Return, token string) { _ = os.WriteFile(token, []byte("\n"), 0o600) },
	}
	for name, spoil := range tests {
		t.Run(name, func(t *testing.T) {
			server, wanted := healthy(), change
			client, token := newGitea(t, server)
			spoil(server, &wanted, token)
			if _, err := client.Return(context.Background(), wanted); !errors.Is(err, ErrRefused) {
				t.Fatal(err)
			}
			if server.writes != 0 {
				t.Fatal("something was written")
			}
		})
	}
}

func TestAStoppedGitIsNotARefusal(t *testing.T) {
	server := healthy()
	client, _ := newGitea(t, server)
	server.down = true
	if _, err := client.Return(context.Background(), change); err == nil || errors.Is(err, ErrRefused) || errors.Is(err, ErrOtherVersion) {
		t.Fatal(err)
	}
	server.down = false
	if _, err := client.Return(context.Background(), change); err != nil {
		t.Fatal(err)
	}
}

func TestANewTokenIsUsedWithoutARestart(t *testing.T) {
	server := healthy()
	client, token := newGitea(t, server)
	server.token = "second"
	if _, err := client.Return(context.Background(), change); !errors.Is(err, ErrRefused) {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Return(context.Background(), change); err != nil {
		t.Fatal(err)
	}
}

func TestErrorsDoNotShowTheToken(t *testing.T) {
	server := healthy()
	client, _ := newGitea(t, server)
	server.token = "other"
	_, err := client.Return(context.Background(), change)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal(err)
	}
}

func TestWrongSettingsAreRefused(t *testing.T) {
	for _, settings := range [][2]string{{"", "a/b"}, {"gitea:3000", "a/b"}, {"http://", "a/b"}, {"http://gitea", ""}, {"http://gitea", "platform"}, {"http://gitea", "a/b/../c"}} {
		if _, err := NewGitea(settings[0], settings[1], "token", time.Second); err == nil {
			t.Errorf("%q was accepted", settings)
		}
	}
}

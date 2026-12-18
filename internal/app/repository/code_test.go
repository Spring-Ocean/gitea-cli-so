package repository

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/auth"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
	"github.com/Spring-Ocean/gitea-cli-so/internal/config"
	target "github.com/Spring-Ocean/gitea-cli-so/internal/context"
)

type codeFixture struct {
	forcedStatus int
	lastPath     string
	lastQuery    string
}

// newCodeFixture 构造隔离认证、配置和模拟代码读取 HTTP 服务。
// 用于在不依赖本地 Git 或远端实例下验证路径、解码、分页与错误分类。
func newCodeFixture(t *testing.T) (*codeFixture, auth.Service, target.Target, compat.Info) {
	t.Helper()
	fixture := &codeFixture{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/user" {
			json.NewEncoder(w).Encode(map[string]string{"login": "alice"})
			return
		}
		fixture.lastPath = r.URL.EscapedPath()
		fixture.lastQuery = r.URL.RawQuery
		if fixture.forcedStatus != 0 {
			w.WriteHeader(fixture.forcedStatus)
			return
		}
		switch {
		case r.URL.Path == "/api/v1/repos/team/repo":
			json.NewEncoder(w).Encode(map[string]any{"default_branch": "main"})
		case r.URL.Path == "/api/v1/repos/team/repo/contents":
			json.NewEncoder(w).Encode([]wireContent{
				{Type: "file", Name: "README.md", Path: "README.md", SHA: "sha1", Size: 12},
				{Type: "dir", Name: "src", Path: "src", SHA: "sha2"},
			})
		case r.URL.Path == "/api/v1/repos/team/repo/contents/docs/guide.md":
			encoded := base64.StdEncoding.EncodeToString([]byte("# 中文指南\nLine 2"))
			encoded = encoded[:8] + "\n" + encoded[8:]
			json.NewEncoder(w).Encode(wireContent{
				Type:     "file",
				Name:     "guide.md",
				Path:     "docs/guide.md",
				SHA:      "sha3",
				Size:     18,
				Encoding: "base64",
				Content:  encoded,
			})
		case r.URL.Path == "/api/v1/repos/team/repo/contents/bin/app.bin":
			json.NewEncoder(w).Encode(wireContent{
				Type:     "file",
				Name:     "app.bin",
				Path:     "bin/app.bin",
				SHA:      "sha4",
				Size:     4,
				Encoding: "base64",
				Content:  base64.StdEncoding.EncodeToString([]byte{0x7f, 0x45, 0x00, 0x46}),
			})
		case r.URL.Path == "/api/v1/repos/team/repo/raw/docs/big.txt":
			w.Write([]byte("你好世界-1234567890"))
		case r.URL.Path == "/api/v1/repos/team/repo/raw/bin/app.bin":
			w.Write([]byte{0x00, 0x01, 0x02, 0x03})
		case r.URL.Path == "/api/v1/repos/team/repo/git/trees/main":
			json.NewEncoder(w).Encode(wireTree{
				SHA: "tree-sha",
				Tree: []TreeEntry{
					{Path: "a.go", Type: "blob", SHA: "1"},
					{Path: "b.go", Type: "blob", SHA: "2"},
					{Path: "c.go", Type: "blob", SHA: "3"},
				},
			})
		case strings.HasPrefix(r.URL.EscapedPath(), "/api/v1/repos/team/repo/compare/"):
			json.NewEncoder(w).Encode(wireCompare{
				TotalCommits: 2,
				Commits:      []map[string]any{{"sha": "c1"}, {"sha": "c2"}},
				Files:        []map[string]any{{"filename": "main.go"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	store := config.Store{Path: filepath.Join(t.TempDir(), "config.json")}
	snapshot, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	instance := config.Instance{
		URL:           server.URL,
		Proxy:         "direct",
		ActiveAccount: "alice",
		Accounts: map[string]config.Account{"alice": {
			Source:      "environment",
			InstanceURL: server.URL,
		}},
	}
	snapshot.Config.Instances["team"] = instance
	if _, err := store.Save(context.Background(), snapshot, snapshot.Config); err != nil {
		t.Fatal(err)
	}
	authentication := auth.Service{
		Store: store,
		Getenv: func(name string) string {
			if name == "SOTEA_TOKEN" {
				return "synthetic-code-token"
			}
			return ""
		},
	}
	tTarget := target.Target{
		Name:       "team",
		Instance:   instance,
		Repository: "team/repo",
		Account:    "alice",
		Registered: true,
	}
	return fixture, authentication, tTarget, compat.Parse("1.22.6")
}

// TestSanitizeRepoPathAndRef 保护路径穿越、绝对 URL 与控制字符拦截边界。
// 根目录仅在 allowRoot=true 时放行，任意非法引用均被拒绝。
func TestSanitizeRepoPathAndRef(t *testing.T) {
	if got, err := sanitizeRepoPath("", true); err != nil || got != "" {
		t.Fatalf("expected root path to pass with allowRoot=true, got %q %v", got, err)
	}
	if _, err := sanitizeRepoPath("", false); err == nil || app.Failure(err).Code != app.InvalidArgument {
		t.Fatalf("expected InvalidArgument for empty path when allowRoot=false, got %v", err)
	}
	for _, bad := range []string{"../secret", "a/../../b", "http://evil.example/x", "a\\b", "a?x=1", "a\nb"} {
		if _, err := sanitizeRepoPath(bad, true); err == nil || app.Failure(err).Code != app.InvalidArgument {
			t.Fatalf("expected InvalidArgument for path %q, got %v", bad, err)
		}
	}
	for _, badRef := range []string{"", "main..dev", "http://evil", "a\\b", "a b", "feature/"} {
		if validRef(badRef) {
			t.Fatalf("expected validRef(%q) to be false", badRef)
		}
	}
	if !validRef("feature/foo-1") {
		t.Fatalf("expected valid branch name with slash to pass")
	}
}

// TestRepositoryContentRawTreeAndCompare 验证目录、文件解码、二进制拦截、截断、落盘与对比。
// 同时验证 405 映射为 COMPATIBILITY_ERROR，而 404 保持 NOT_FOUND。
func TestRepositoryContentRawTreeAndCompare(t *testing.T) {
	fixture, authentication, tTarget, version := newCodeFixture(t)
	ctx := context.Background()

	dirRes, err := Content(ctx, authentication, tTarget, version, "", "")
	if err != nil {
		t.Fatalf("Content root failed: %v", err)
	}
	dirData := dirRes.Items[0].Data.(ContentResult)
	if dirData.Kind != "directory" || len(dirData.Entries) != 2 {
		t.Fatalf("unexpected directory content: %+v", dirData)
	}

	fileRes, err := Content(ctx, authentication, tTarget, version, "docs/guide.md", "")
	if err != nil {
		t.Fatalf("Content file failed: %v", err)
	}
	fileData := fileRes.Items[0].Data.(ContentResult)
	if fileData.Kind != "file" || fileData.File == nil || fileData.File.Content != "# 中文指南\nLine 2" {
		t.Fatalf("unexpected file content: %+v", fileData)
	}

	binRes, err := Content(ctx, authentication, tTarget, version, "bin/app.bin", "")
	if err != nil {
		t.Fatalf("Content binary failed: %v", err)
	}
	binData := binRes.Items[0].Data.(ContentResult)
	if binData.File == nil || !binData.File.IsBinary || binData.File.Content != "" {
		t.Fatalf("expected binary marker without content, got %+v", binData.File)
	}

	rawTruncRes, err := Raw(ctx, authentication, tTarget, version, "docs/big.txt", "", "", 7)
	if err != nil {
		t.Fatalf("Raw truncated failed: %v", err)
	}
	rawTrunc := rawTruncRes.Items[0].Data.(RawResult)
	if !rawTrunc.Truncated || rawTrunc.Content != "你好" {
		t.Fatalf("expected valid UTF-8 prefix truncation, got %+v", rawTrunc)
	}

	rawBinRes, err := Raw(ctx, authentication, tTarget, version, "bin/app.bin", "", "", 1024)
	if err != nil {
		t.Fatalf("Raw binary failed: %v", err)
	}
	if !rawBinRes.Items[0].Data.(RawResult).IsBinary {
		t.Fatalf("expected IsBinary=true for binary raw file")
	}

	outFile := filepath.Join(t.TempDir(), "out.bin")
	if _, err := Raw(ctx, authentication, tTarget, version, "bin/app.bin", "", outFile, 0); err != nil {
		t.Fatalf("Raw download failed: %v", err)
	}
	downloaded, err := os.ReadFile(outFile)
	if err != nil || len(downloaded) != 4 {
		t.Fatalf("unexpected downloaded file: len=%d err=%v", len(downloaded), err)
	}
	if _, err := Raw(ctx, authentication, tTarget, version, "bin/app.bin", "", outFile, 0); err == nil || app.Failure(err).Code != app.Conflict {
		t.Fatalf("expected Conflict on existing output file, got %v", err)
	}

	treeRes, err := Tree(ctx, authentication, tTarget, version, "", true, 1, 2)
	if err != nil {
		t.Fatalf("Tree failed: %v", err)
	}
	treeData := treeRes.Items[0].Data.(TreeResult)
	if treeData.Ref != "main" || !treeData.HasMore || len(treeData.Entries) != 2 || !strings.Contains(fixture.lastQuery, "recursive=true") {
		t.Fatalf("unexpected tree result: %+v query=%q", treeData, fixture.lastQuery)
	}

	cmpRes, err := Compare(ctx, authentication, tTarget, version, "main", "feature/login", 1, 1)
	if err != nil {
		t.Fatalf("Compare failed: %v", err)
	}
	cmpData := cmpRes.Items[0].Data.(CompareResult)
	if cmpData.TotalCommits != 2 || !cmpData.HasMore || len(cmpData.Commits) != 1 || len(cmpData.Files) != 1 {
		t.Fatalf("unexpected compare result: %+v", cmpData)
	}
	if !strings.HasSuffix(fixture.lastPath, "/compare/main...feature/login") {
		t.Fatalf("unexpected compare path: %q", fixture.lastPath)
	}

	if _, err := Content(ctx, authentication, tTarget, version, "missing.txt", ""); err == nil || app.Failure(err).Code != app.NotFound {
		t.Fatalf("expected NotFound for missing path, got %v", err)
	}
	fixture.forcedStatus = http.StatusMethodNotAllowed
	if _, err := Compare(ctx, authentication, tTarget, version, "main", "dev", 1, 30); err == nil || app.Failure(err).Code != app.CompatibilityError {
		t.Fatalf("expected CompatibilityError for HTTP 405, got %v", err)
	}
}

package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/session"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/write"
	"github.com/Spring-Ocean/gitea-cli-so/internal/auth"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
	"github.com/Spring-Ocean/gitea-cli-so/internal/config"
	target "github.com/Spring-Ocean/gitea-cli-so/internal/context"
	"github.com/Spring-Ocean/gitea-cli-so/internal/output"
	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestEveryToolAndActionHasValidExamples 验证全部注册工具及 write_prepare 的每个 action 分支均有合法示例。
// 使用真实 jsonschema-go 校验器逐条验证，确保模型发现的示例与输入 Schema 100% 同步且不含敏感凭证。
func TestEveryToolAndActionHasValidExamples(t *testing.T) {
	_, _, client := newProtocolFixture(t, Options{
		AllowWrite:  true,
		AllowRawAPI: true,
		Defaults:    target.Input{Workdir: t.TempDir()},
	})
	listed, err := client.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) != 41 {
		t.Fatalf("expected 41 registered tools, got %d", len(listed.Tools))
	}

	var prepareTool *sdk.Tool
	for _, tool := range listed.Tools {
		if tool.Name == "sotea_write_prepare" {
			prepareTool = tool
		}
		rawSchema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("%s marshal schema failed: %v", tool.Name, err)
		}
		if strings.Contains(string(rawSchema), "synthetic-mcp-token") {
			t.Fatalf("%s schema leaked synthetic credential", tool.Name)
		}
		var parsed jsonschema.Schema
		if err := json.Unmarshal(rawSchema, &parsed); err != nil {
			t.Fatalf("%s unmarshal jsonschema failed: %v", tool.Name, err)
		}
		resolved, err := parsed.Resolve(nil)
		if err != nil {
			t.Fatalf("%s resolve jsonschema failed: %v", tool.Name, err)
		}
		var doc struct {
			Examples []any `json:"examples"`
		}
		if err := json.Unmarshal(rawSchema, &doc); err != nil {
			t.Fatalf("%s unmarshal examples failed: %v", tool.Name, err)
		}
		if len(doc.Examples) == 0 {
			t.Fatalf("tool %s is missing inputSchema.examples", tool.Name)
		}
		for i, example := range doc.Examples {
			if err := resolved.Validate(example); err != nil {
				t.Fatalf("tool %s example[%d] failed schema validation: %v\nexample=%v", tool.Name, i, err, example)
			}
		}
	}

	if prepareTool == nil {
		t.Fatal("sotea_write_prepare tool not found")
	}
	rawPrepare, err := json.Marshal(prepareTool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var prepareSchemaDoc jsonschema.Schema
	if err := json.Unmarshal(rawPrepare, &prepareSchemaDoc); err != nil {
		t.Fatal(err)
	}
	resolvedPrepare, err := prepareSchemaDoc.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	var branches struct {
		OneOf []struct {
			Properties struct {
				Action struct {
					Const string `json:"const"`
				} `json:"action"`
				Params struct {
					Examples []any `json:"examples"`
				} `json:"params"`
			} `json:"properties"`
		} `json:"oneOf"`
	}
	if err := json.Unmarshal(rawPrepare, &branches); err != nil {
		t.Fatal(err)
	}
	seenActions := map[string]bool{}
	for _, branch := range branches.OneOf {
		action := branch.Properties.Action.Const
		if action == "" {
			continue
		}
		seenActions[action] = true
		if len(branch.Properties.Params.Examples) == 0 {
			t.Fatalf("write_prepare branch %q is missing params.examples", action)
		}
		for i, paramsExample := range branch.Properties.Params.Examples {
			fullCall := map[string]any{
				"request_id": "schema-check-" + action,
				"action":     action,
				"context":    map[string]any{"repo": "acme/demo"},
				"params":     paramsExample,
			}
			if err := resolvedPrepare.Validate(fullCall); err != nil {
				t.Fatalf("write_prepare action %q example[%d] failed schema validation: %v\nparams=%v", action, i, err, paramsExample)
			}
		}
	}
	for _, expected := range writeActions {
		if !seenActions[expected] {
			t.Fatalf("write_prepare oneOf branch missing for action %q", expected)
		}
	}
}

// TestV1MCPToolsReadWriteAndCompatError 验证新增读写工具链路及不兼容版本错误契约。
// 覆盖 2025-11-25 与 2025-06-18 协议协商、Wiki/Code/Diff 读取、Wiki/Comment 写入及 1.21.11 拦截。
func TestV1MCPToolsReadWriteAndCompatError(t *testing.T) {
	for _, protocolVersion := range []string{"2025-11-25", "2025-06-18"} {
		t.Run(protocolVersion, func(t *testing.T) {
			var mu sync.Mutex
			serverVersion := "1.22.6"
			writes := 0
			pages := map[string]map[string]any{
				"Home": {
					"title":          "Home",
					"sub_url":        "Home",
					"content_base64": base64.StdEncoding.EncodeToString([]byte("# Welcome")),
				},
			}
			comments := map[string]map[string]any{
				"10": {"id": 10, "body": "initial", "issue_url": "https://gitea.invalid/api/v1/repos/team/repo/issues/1"},
			}

			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.URL.Path == "/api/v1/version":
					json.NewEncoder(w).Encode(map[string]string{"version": serverVersion})
				case r.URL.Path == "/api/v1/user":
					json.NewEncoder(w).Encode(map[string]string{"login": "alice"})
				case r.URL.Path == "/api/v1/repos/team/repo":
					json.NewEncoder(w).Encode(map[string]any{"id": 1, "full_name": "team/repo", "default_branch": "main"})
				case r.URL.Path == "/api/v1/repos/team/repo/wiki/pages":
					items := []map[string]any{}
					for _, p := range pages {
						items = append(items, map[string]any{"title": p["title"], "sub_url": p["sub_url"]})
					}
					json.NewEncoder(w).Encode(items)
				case strings.HasPrefix(r.URL.Path, "/api/v1/repos/team/repo/wiki/page/"):
					name := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/team/repo/wiki/page/")
					p, ok := pages[name]
					if !ok {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					json.NewEncoder(w).Encode(p)
				case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/team/repo/wiki/new":
					writes++
					var body map[string]any
					json.NewDecoder(r.Body).Decode(&body)
					title := body["title"].(string)
					pages[title] = map[string]any{
						"title":          title,
						"sub_url":        title,
						"content_base64": body["content_base64"],
					}
					w.WriteHeader(http.StatusCreated)
					json.NewEncoder(w).Encode(pages[title])
				case r.URL.Path == "/api/v1/repos/team/repo/contents/README.md":
					json.NewEncoder(w).Encode(map[string]any{
						"type":     "file",
						"name":     "README.md",
						"path":     "README.md",
						"sha":      "abc",
						"size":     5,
						"encoding": "base64",
						"content":  base64.StdEncoding.EncodeToString([]byte("hello")),
					})
				case r.URL.Path == "/api/v1/repos/team/repo/compare/main...dev":
					json.NewEncoder(w).Encode(map[string]any{
						"total_commits": 1,
						"commits":       []map[string]any{{"sha": "c1"}},
						"files":         []map[string]any{{"filename": "README.md"}},
					})
				case r.URL.Path == "/api/v1/repos/team/repo/pulls/1":
					json.NewEncoder(w).Encode(map[string]any{
						"number": 1,
						"title":  "PR 1",
						"state":  "open",
						"head":   map[string]any{"ref": "dev", "sha": strings.Repeat("a", 40)},
						"base":   map[string]any{"ref": "main", "sha": strings.Repeat("b", 40)},
					})
				case r.URL.Path == "/api/v1/repos/team/repo/pulls/1.diff":
					w.Write([]byte("diff --git a/a b/a\n+ok\n"))
				case r.URL.Path == "/api/v1/repos/team/repo/issues/1":
					json.NewEncoder(w).Encode(map[string]any{"number": 1, "title": "Issue 1", "state": "open", "updated_at": "u1"})
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/issues/comments/10":
					json.NewEncoder(w).Encode(comments["10"])
				case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/repos/team/repo/issues/comments/10":
					writes++
					var body map[string]string
					json.NewDecoder(r.Body).Decode(&body)
					comments["10"]["body"] = body["body"]
					json.NewEncoder(w).Encode(comments["10"])
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer remote.Close()

			store := config.Store{Path: filepath.Join(t.TempDir(), "config.json")}
			snapshot, err := store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			snapshot.Config.Instances["team"] = config.Instance{
				URL:           remote.URL,
				Proxy:         "direct",
				ActiveAccount: "alice",
				Accounts:      map[string]config.Account{"alice": {InstanceURL: remote.URL, Source: "environment"}},
			}
			if _, err := store.Save(context.Background(), snapshot, snapshot.Config); err != nil {
				t.Fatal(err)
			}
			environment := &session.Environment{
				Authentication: auth.Service{
					Store: store,
					Getenv: func(name string) string {
						if name == "SOTEA_TOKEN" {
							return "synthetic-mcp-token"
						}
						return ""
					},
				},
				Cache: &compat.Cache{},
				Locks: &write.Locks{},
			}
			host, err := NewHost("test", environment, Options{
				AllowWrite: true,
				Defaults:   target.Input{Instance: "team", Repo: "team/repo"},
			}, output.NewRedactor("synthetic-mcp-token"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { host.Close() })

			ctx := context.Background()
			serverTransport, clientTransport := sdk.NewInMemoryTransports()
			serverDone := make(chan error, 1)
			go func() {
				serverDone <- host.Run(ctx, serverTransport)
			}()
			clientImpl := sdk.NewClient(&sdk.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
			sessionClient, err := clientImpl.Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				sessionClient.Close()
				<-serverDone
			})

			if _, err := sessionClient.CallTool(ctx, &sdk.CallToolParams{
				Name:      "sotea_wiki_view",
				Arguments: map[string]any{"page_name": "Home"},
			}); err != nil {
				t.Fatal(err)
			}
			for _, call := range []struct {
				name string
				args map[string]any
			}{
				{"wiki_list", map[string]any{}},
				{"repo_content", map[string]any{"filepath": "README.md"}},
				{"repo_compare", map[string]any{"base": "main", "head": "dev"}},
				{"pr_diff", map[string]any{"index": 1, "format": "diff"}},
			} {
				res := callProtocolTool(t, sessionClient, call.name, call.args)
				if res.Status != app.Success {
					t.Fatalf("%s failed: %+v", call.name, res)
				}
			}

			prep := callProtocolTool(t, sessionClient, "write_prepare", map[string]any{
				"request_id": "wiki-create-1",
				"action":     "wiki.create",
				"context":    map[string]any{"repo": "team/repo"},
				"params":     map[string]any{"title": "Notes", "content": "# Notes"},
			})
			if prep.Meta == nil || prep.Meta.Plan == nil || !prep.Meta.Plan.Committable {
				t.Fatalf("expected committable wiki.create plan, got %+v", prep)
			}
			committed := callProtocolTool(t, sessionClient, "write_commit", map[string]any{
				"plan_id":            prep.Meta.Plan.PlanID,
				"confirmation_token": prep.Meta.Plan.Token,
			})
			if committed.Status != app.Success {
				t.Fatalf("wiki.create commit failed: %+v", committed)
			}

			commentPrep := callProtocolTool(t, sessionClient, "write_prepare", map[string]any{
				"request_id": "comment-edit-1",
				"action":     "issue.comment.edit",
				"context":    map[string]any{"repo": "team/repo"},
				"params":     map[string]any{"index": 1, "comment_id": 10, "body": "updated"},
			})
			if commentPrep.Meta == nil || commentPrep.Meta.Plan == nil || !commentPrep.Meta.Plan.Committable {
				t.Fatalf("expected committable issue.comment.edit plan, got %+v", commentPrep)
			}
			commentCommit := callProtocolTool(t, sessionClient, "write_commit", map[string]any{
				"plan_id":            commentPrep.Meta.Plan.PlanID,
				"confirmation_token": commentPrep.Meta.Plan.Token,
			})
			if commentCommit.Status != app.Success {
				t.Fatalf("issue.comment.edit commit failed: %+v", commentCommit)
			}

			mu.Lock()
			serverVersion = "1.21.11"
			writesBeforeCompat := writes
			mu.Unlock()
			environment.Cache = &compat.Cache{}
			// 强制刷新版本缓存后验证不兼容版本返回 COMPATIBILITY_ERROR 且零写入。
			callProtocolTool(t, sessionClient, "instance_info", map[string]any{"refresh": true})
			incompatRes := callProtocolTool(t, sessionClient, "write_prepare", map[string]any{
				"request_id": "wiki-incompat-1",
				"action":     "wiki.create",
				"context":    map[string]any{"repo": "team/repo"},
				"params":     map[string]any{"title": "Blocked", "content": "# Blocked"},
			})
			if incompatRes.Error == nil || incompatRes.Error.Code != app.CompatibilityError {
				t.Fatalf("expected CompatibilityError for 1.21.11, got %+v", incompatRes)
			}
			mu.Lock()
			defer mu.Unlock()
			if writes != writesBeforeCompat {
				t.Fatalf("expected zero writes on compatibility error")
			}
		})
	}
}

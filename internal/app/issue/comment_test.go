package issue

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/write"
	"github.com/Spring-Ocean/gitea-cli-so/internal/auth"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
	"github.com/Spring-Ocean/gitea-cli-so/internal/config"
	target "github.com/Spring-Ocean/gitea-cli-so/internal/context"
)

// TestIssueCommentEditAndDeleteLifecycle 保护 Issue 评论编辑、删除、归属校验与类型边界。
// 跨 Issue 评论返回 Conflict，传入 PR 编号返回 RESOURCE_TYPE_MISMATCH，不兼容版本零写入拦截。
func TestIssueCommentEditAndDeleteLifecycle(t *testing.T) {
	var mu sync.Mutex
	writes := 0
	comments := map[string]map[string]any{
		"10": {"id": 10, "body": "original", "issue_url": "https://gitea.invalid/api/v1/repos/team/repo/issues/1"},
		"11": {"id": 11, "body": "other issue", "issue_url": "https://gitea.invalid/api/v1/repos/team/repo/issues/2"},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/user" {
			json.NewEncoder(w).Encode(map[string]string{"login": "alice"})
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/issues/1":
			json.NewEncoder(w).Encode(Issue{Number: 1, Title: "issue 1", State: "open", UpdatedAt: "t1"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/issues/9":
			json.NewEncoder(w).Encode(Issue{Number: 9, Title: "pr 9", State: "open", PullRequest: json.RawMessage(`{"merged":false}`)})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/repos/team/repo/issues/comments/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/team/repo/issues/comments/")
			item, ok := comments[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			json.NewEncoder(w).Encode(item)
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/repos/team/repo/issues/comments/10":
			writes++
			var body struct {
				Body string `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			comments["10"]["body"] = body.Body
			json.NewEncoder(w).Encode(comments["10"])
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/repos/team/repo/issues/comments/10":
			writes++
			delete(comments, "10")
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	store := config.Store{Path: filepath.Join(t.TempDir(), "config.json")}
	snapshot, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	instance := config.Instance{
		URL:           server.URL,
		Proxy:         "direct",
		ActiveAccount: "alice",
		Accounts:      map[string]config.Account{"alice": {Source: "environment", InstanceURL: server.URL}},
	}
	snapshot.Config.Instances["team"] = instance
	snapshot, err = store.Save(context.Background(), snapshot, snapshot.Config)
	if err != nil {
		t.Fatal(err)
	}
	service := Service{
		Auth: auth.Service{
			Store: store,
			Getenv: func(name string) string {
				if name == "SOTEA_TOKEN" {
					return "synthetic-token"
				}
				return ""
			},
		},
		Target: target.Target{
			Name:       "team",
			Instance:   instance,
			Repository: "team/repo",
			Account:    "alice",
			Registered: true,
		},
		Version:  compat.Parse("1.22.6"),
		Revision: snapshot.RevisionKey(),
		Locks:    &write.Locks{},
	}

	ctx := context.Background()
	updatedBody := "updated comment"
	editPlan, err := service.Prepare(ctx, Request{
		Operation: "issue.comment.edit",
		Numbers:   []int64{1},
		CommentID: 10,
		Changes:   Changes{Body: &updatedBody},
	})
	if err != nil {
		t.Fatalf("Prepare edit failed: %v", err)
	}
	if editPlan.Preview().Comment["body"] != "original" {
		t.Fatalf("expected preview comment snapshot, got %+v", editPlan.Preview().Comment)
	}
	editRes, err := service.Commit(ctx, editPlan)
	if err != nil || editRes.Status != app.Success {
		t.Fatalf("Commit edit failed: res=%+v err=%v", editRes, err)
	}

	delPlan, err := service.Prepare(ctx, Request{
		Operation: "issue.comment.delete",
		Numbers:   []int64{1},
		CommentID: 10,
	})
	if err != nil {
		t.Fatalf("Prepare delete failed: %v", err)
	}
	delRes, err := service.Commit(ctx, delPlan)
	if err != nil || delRes.Status != app.Success {
		t.Fatalf("Commit delete failed: res=%+v err=%v", delRes, err)
	}

	if _, err := service.Prepare(ctx, Request{
		Operation: "issue.comment.delete",
		Numbers:   []int64{1},
		CommentID: 11,
	}); err == nil || app.Failure(err).Code != app.Conflict {
		t.Fatalf("expected Conflict for cross-issue comment, got %v", err)
	}

	if _, err := service.Prepare(ctx, Request{
		Operation: "issue.comment.delete",
		Numbers:   []int64{9},
		CommentID: 10,
	}); err == nil || app.Failure(err).Code != app.ResourceTypeMismatch {
		t.Fatalf("expected ResourceTypeMismatch for PR number, got %v", err)
	}

	empty := "   "
	if _, err := service.Prepare(ctx, Request{
		Operation: "issue.comment.edit",
		Numbers:   []int64{1},
		CommentID: 11,
		Changes:   Changes{Body: &empty},
	}); err == nil || app.Failure(err).Code != app.InvalidArgument {
		t.Fatalf("expected InvalidArgument for empty edit body, got %v", err)
	}

	writesBefore := writes
	oldService := service
	oldService.Version = compat.Parse("1.21.11")
	if _, err := oldService.Prepare(ctx, Request{
		Operation: "issue.comment.edit",
		Numbers:   []int64{1},
		CommentID: 10,
		Changes:   Changes{Body: &updatedBody},
	}); err == nil || app.Failure(err).Code != app.CompatibilityError {
		t.Fatalf("expected CompatibilityError for 1.21.11, got %v", err)
	}
	if writes != writesBefore {
		t.Fatalf("expected zero writes on compatibility rejection")
	}
}

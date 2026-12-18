package pullrequest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/issue"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/write"
	"github.com/Spring-Ocean/gitea-cli-so/internal/auth"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
	"github.com/Spring-Ocean/gitea-cli-so/internal/config"
	target "github.com/Spring-Ocean/gitea-cli-so/internal/context"
)

// TestPRDiffLineReviewsDeleteAndComments 验证 PR Diff、行级审查、审查删除及 PR 评论管理。
// 同时覆盖普通 Issue 拒绝、行评论与 review_id 互斥、跨 PR 评论拒绝与 HTTP 405 分类。
func TestPRDiffLineReviewsDeleteAndComments(t *testing.T) {
	var mu sync.Mutex
	forcedReviewCommentsStatus := 0
	headSHA := strings.Repeat("a", 40)
	repo := Repository{ID: 1, FullName: "team/repo", DefaultBranch: "main"}
	reviews := map[string]Review{
		"55": {ID: 55, State: "COMMENT", CommitID: headSHA, Body: "line review", User: issue.User{Login: "alice"}},
	}
	comments := map[string]map[string]any{
		"20": {"id": 20, "body": "pr comment", "issue_url": "https://gitea.invalid/api/v1/repos/team/repo/pulls/1"},
		"21": {"id": 21, "body": "other pr", "issue_url": "https://gitea.invalid/api/v1/repos/team/repo/pulls/2"},
	}
	var lastReviewPayload map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/user" {
			json.NewEncoder(w).Encode(map[string]string{"login": "alice"})
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if forcedReviewCommentsStatus != 0 && strings.HasSuffix(r.URL.Path, "/reviews/55/comments") {
			w.WriteHeader(forcedReviewCommentsStatus)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/pulls/1":
			json.NewEncoder(w).Encode(PullRequest{
				Issue: issue.Issue{Number: 1, Title: "PR 1", State: "open"},
				Head:  Branch{Ref: "feature", SHA: headSHA, Repo: repo},
				Base:  Branch{Ref: "main", SHA: strings.Repeat("b", 40), Repo: repo},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/pulls/9":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/issues/9":
			json.NewEncoder(w).Encode(issue.Issue{Number: 9, Title: "Issue 9", State: "open"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/pulls/1.diff":
			w.Write([]byte("diff --git a/a.go b/a.go\n+你好世界"))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/pulls/1.patch":
			w.Write([]byte("From abc Mon Sep 17 00:00:00 2001\n"))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/git/commits/"+headSHA:
			json.NewEncoder(w).Encode(map[string]string{"sha": headSHA})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/pulls/1/reviews/55/comments":
			json.NewEncoder(w).Encode([]map[string]any{{"id": 100, "path": "a.go", "body": "nit"}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/repo/pulls/1/reviews/55":
			review, ok := reviews["55"]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			json.NewEncoder(w).Encode(review)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/team/repo/pulls/1/reviews":
			if err := json.NewDecoder(r.Body).Decode(&lastReviewPayload); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			json.NewEncoder(w).Encode(Review{ID: 56, State: "COMMENT", CommitID: headSHA, Body: ""})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/repos/team/repo/pulls/1/reviews/55":
			delete(reviews, "55")
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/repos/team/repo/issues/comments/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/team/repo/issues/comments/")
			item, ok := comments[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			json.NewEncoder(w).Encode(item)
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/repos/team/repo/issues/comments/20":
			var body struct {
				Body string `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			comments["20"]["body"] = body.Body
			json.NewEncoder(w).Encode(comments["20"])
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/repos/team/repo/issues/comments/20":
			delete(comments, "20")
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
	service := Service{Service: write.Service{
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
	}}

	ctx := context.Background()
	diffRes, err := service.Diff(ctx, 1, "diff", "", 30)
	if err != nil {
		t.Fatalf("Diff failed: %v", err)
	}
	diffData := diffRes.Items[0].Data.(DiffResult)
	if !diffData.Truncated || !strings.HasSuffix(diffData.Content, "+你") {
		t.Fatalf("expected valid UTF-8 truncated diff, got %+v", diffData)
	}

	patchFile := filepath.Join(t.TempDir(), "pr.patch")
	if _, err := service.Diff(ctx, 1, "patch", patchFile, 0); err != nil {
		t.Fatalf("Diff output failed: %v", err)
	}
	if data, err := os.ReadFile(patchFile); err != nil || !strings.Contains(string(data), "From abc") {
		t.Fatalf("unexpected patch file: %q err=%v", string(data), err)
	}
	if _, err := service.Diff(ctx, 1, "patch", patchFile, 0); err == nil || app.Failure(err).Code != app.Conflict {
		t.Fatalf("expected Conflict on existing patch output, got %v", err)
	}
	if _, err := service.Diff(ctx, 9, "diff", "", 0); err == nil || app.Failure(err).Code != app.ResourceTypeMismatch {
		t.Fatalf("expected ResourceTypeMismatch for issue #9, got %v", err)
	}

	rcRes, err := service.ReviewComments(ctx, 1, 55, 1, 30, false)
	if err != nil {
		t.Fatalf("ReviewComments failed: %v", err)
	}
	if len(rcRes.Items[0].Data.(app.Page[map[string]any]).Items) != 1 {
		t.Fatalf("expected 1 review comment, got %+v", rcRes)
	}

	linePlan, err := service.Prepare(ctx, Request{
		Operation: "pr.review.create",
		Numbers:   []int64{1},
		Event:     "comment",
		Comments: []ReviewLineComment{{
			Path:        "a.go",
			Body:        "fix this",
			NewPosition: 3,
		}},
	})
	if err != nil {
		t.Fatalf("Prepare line review failed: %v", err)
	}
	lineRes, err := service.Commit(ctx, linePlan)
	if err != nil || lineRes.Status != app.Success {
		t.Fatalf("Commit line review failed: res=%+v err=%v", lineRes, err)
	}
	if _, ok := lastReviewPayload["comments"]; !ok {
		t.Fatalf("expected comments array in review payload: %+v", lastReviewPayload)
	}

	if _, err := service.Prepare(ctx, Request{
		Operation: "pr.review.create",
		Numbers:   []int64{1},
		Event:     "comment",
		ReviewID:  55,
		Comments:  []ReviewLineComment{{Path: "a.go", Body: "x", NewPosition: 1}},
	}); err == nil || app.Failure(err).Code != app.InvalidArgument {
		t.Fatalf("expected InvalidArgument when combining review_id and comments, got %v", err)
	}

	delRevPlan, err := service.Prepare(ctx, Request{
		Operation: "pr.review.delete",
		Numbers:   []int64{1},
		ReviewID:  55,
	})
	if err != nil {
		t.Fatalf("Prepare review delete failed: %v", err)
	}
	delRevRes, err := service.Commit(ctx, delRevPlan)
	if err != nil || delRevRes.Status != app.Success {
		t.Fatalf("Commit review delete failed: res=%+v err=%v", delRevRes, err)
	}

	edited := "pr comment edited"
	editCommentPlan, err := service.Prepare(ctx, Request{
		Operation: "pr.comment.edit",
		Numbers:   []int64{1},
		CommentID: 20,
		Changes:   issue.Changes{Body: &edited},
	})
	if err != nil {
		t.Fatalf("Prepare pr comment edit failed: %v", err)
	}
	if res, err := service.Commit(ctx, editCommentPlan); err != nil || res.Status != app.Success {
		t.Fatalf("Commit pr comment edit failed: res=%+v err=%v", res, err)
	}

	delCommentPlan, err := service.Prepare(ctx, Request{
		Operation: "pr.comment.delete",
		Numbers:   []int64{1},
		CommentID: 20,
	})
	if err != nil {
		t.Fatalf("Prepare pr comment delete failed: %v", err)
	}
	if res, err := service.Commit(ctx, delCommentPlan); err != nil || res.Status != app.Success {
		t.Fatalf("Commit pr comment delete failed: res=%+v err=%v", res, err)
	}

	if _, err := service.Prepare(ctx, Request{
		Operation: "pr.comment.delete",
		Numbers:   []int64{1},
		CommentID: 21,
	}); err == nil || app.Failure(err).Code != app.Conflict {
		t.Fatalf("expected Conflict for cross-PR comment, got %v", err)
	}

	if _, err := service.Prepare(ctx, Request{
		Operation: "pr.comment.delete",
		Numbers:   []int64{9},
		CommentID: 20,
	}); err == nil || app.Failure(err).Code != app.ResourceTypeMismatch {
		t.Fatalf("expected ResourceTypeMismatch for issue #9, got %v", err)
	}

	forcedReviewCommentsStatus = http.StatusMethodNotAllowed
	if _, err := service.ReviewComments(ctx, 1, 55, 1, 30, false); err == nil || app.Failure(err).Code != app.CompatibilityError {
		t.Fatalf("expected CompatibilityError for HTTP 405, got %v", err)
	}
}

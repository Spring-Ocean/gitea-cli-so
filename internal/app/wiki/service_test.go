package wiki

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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

type wikiFixture struct {
	mu           sync.Mutex
	pages        map[string]wirePage
	revisions    map[string][]Commit
	writes       int
	forcedStatus int
	lastRawPath  string
}

// newWikiFixture 构建隔离的认证、配置与模拟 Wiki HTTP 服务。
// 每次写入均递增 writes 计数，便于验证零写入与不重复提交契约。
func newWikiFixture(t *testing.T) (*wikiFixture, Service) {
	t.Helper()
	fixture := &wikiFixture{
		pages:     map[string]wirePage{},
		revisions: map[string][]Commit{},
	}
	server := httptest.NewServer(http.HandlerFunc(fixture.handle))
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
	snapshot, err = store.Save(context.Background(), snapshot, snapshot.Config)
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Service: write.Service{
		Auth: auth.Service{
			Store: store,
			Getenv: func(name string) string {
				if name == "SOTEA_TOKEN" {
					return "synthetic-wiki-token"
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
	return fixture, service
}

// handle 提供 Wiki 列表、单页、修订历史与 CRUD 写入的最小服务端模拟。
// 使用 RawPath 记录实际请求转义形式，验证含空格／中文／斜杠的页面名编码。
func (fixture *wikiFixture) handle(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/v1/user" {
		json.NewEncoder(w).Encode(map[string]string{"login": "alice"})
		return
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()

	if fixture.forcedStatus != 0 {
		w.WriteHeader(fixture.forcedStatus)
		return
	}
	rawPath := r.URL.EscapedPath()
	fixture.lastRawPath = rawPath
	prefix := "/api/v1/repos/team/repo/wiki"
	if !strings.HasPrefix(rawPath, prefix) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	rest := strings.TrimPrefix(rawPath, prefix)

	if r.Method == http.MethodGet {
		switch {
		case rest == "/pages":
			items := make([]Meta, 0, len(fixture.pages))
			for _, page := range fixture.pages {
				items = append(items, Meta{
					Title:      page.Title,
					HTMLURL:    page.HTMLURL,
					SubURL:     page.SubURL,
					LastCommit: page.LastCommit,
				})
			}
			json.NewEncoder(w).Encode(items)
		case strings.HasPrefix(rest, "/page/"):
			name, err := url.PathUnescape(strings.TrimPrefix(rest, "/page/"))
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			page, ok := fixture.pages[name]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			json.NewEncoder(w).Encode(page)
		case strings.HasPrefix(rest, "/revisions/"):
			name, err := url.PathUnescape(strings.TrimPrefix(rest, "/revisions/"))
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			commits, ok := fixture.revisions[name]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			pageNum := 1
			if r.URL.Query().Get("page") == "2" {
				pageNum = 2
			}
			if pageNum == 1 && len(commits) > 1 {
				json.NewEncoder(w).Encode(wireRevisions{Commits: commits[:1], Count: int64(len(commits))})
				return
			}
			if pageNum == 2 && len(commits) > 1 {
				json.NewEncoder(w).Encode(wireRevisions{Commits: commits[1:], Count: int64(len(commits))})
				return
			}
			json.NewEncoder(w).Encode(wireRevisions{Commits: commits, Count: int64(len(commits))})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		return
	}

	if r.Method == http.MethodPost && rest == "/new" {
		fixture.writes++
		var body struct {
			Title         string `json:"title"`
			ContentBase64 string `json:"content_base64"`
			Message       string `json:"message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		page := wirePage{
			Title:         body.Title,
			SubURL:        body.Title,
			ContentBase64: body.ContentBase64,
			LastCommit:    Commit{SHA: "sha-created", Message: body.Message},
		}
		fixture.pages[body.Title] = page
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(page)
		return
	}

	if r.Method == http.MethodPatch && strings.HasPrefix(rest, "/page/") {
		fixture.writes++
		name, err := url.PathUnescape(strings.TrimPrefix(rest, "/page/"))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, ok := fixture.pages[name]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Title         string `json:"title"`
			ContentBase64 string `json:"content_base64"`
			Message       string `json:"message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		delete(fixture.pages, name)
		updated := wirePage{
			Title:         body.Title,
			SubURL:        body.Title,
			ContentBase64: body.ContentBase64,
			LastCommit:    Commit{SHA: "sha-updated", Message: body.Message},
		}
		fixture.pages[body.Title] = updated
		json.NewEncoder(w).Encode(updated)
		return
	}

	if r.Method == http.MethodDelete && strings.HasPrefix(rest, "/page/") {
		fixture.writes++
		name, err := url.PathUnescape(strings.TrimPrefix(rest, "/page/"))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if _, ok := fixture.pages[name]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(fixture.pages, name)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	w.WriteHeader(http.StatusNotFound)
}

// TestWikiListViewRevisionsAndErrors 验证只读分页、搜索、Base64 解码、路径安全与错误分类。
// 覆盖含空格／中文／斜杠页名及 403/404 与非法 Base64 响应。
func TestWikiListViewRevisionsAndErrors(t *testing.T) {
	fixture, service := newWikiFixture(t)
	fixture.pages["Home"] = wirePage{
		Title:         "Home",
		SubURL:        "Home",
		ContentBase64: base64.StdEncoding.EncodeToString([]byte("# Welcome")),
		LastCommit:    Commit{SHA: "sha-1"},
	}
	special := "设计/指南 v1"
	fixture.pages[special] = wirePage{
		Title:         special,
		SubURL:        special,
		ContentBase64: base64.StdEncoding.EncodeToString([]byte("# 中文正文")),
		LastCommit:    Commit{SHA: "sha-2"},
	}
	fixture.revisions["Home"] = []Commit{
		{SHA: "rev-2", Message: "second"},
		{SHA: "rev-1", Message: "first"},
	}

	listRes, err := service.List(context.Background(), Filter{Search: "指南", Page: 1, Limit: 30})
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	listPage := listRes.Items[0].Data.(app.Page[Meta])
	if len(listPage.Items) != 1 || listPage.Items[0].Title != special {
		t.Fatalf("unexpected search result: %+v", listPage)
	}

	viewRes, err := service.View(context.Background(), special)
	if err != nil {
		t.Fatalf("View failed: %v", err)
	}
	page := viewRes.Items[0].Data.(Page)
	if page.Content != "# 中文正文" {
		t.Fatalf("expected decoded UTF-8 content, got %q", page.Content)
	}
	if !strings.Contains(fixture.lastRawPath, url.PathEscape(special)) {
		t.Fatalf("expected escaped special page path, got %q", fixture.lastRawPath)
	}

	for _, invalid := range []string{"", " ", "../secret", "http://evil.example/page"} {
		if _, err := service.View(context.Background(), invalid); err == nil || app.Failure(err).Code != app.InvalidArgument {
			t.Fatalf("expected InvalidArgument for %q, got %v", invalid, err)
		}
	}

	revRes, err := service.Revisions(context.Background(), "Home", 1, 1, true)
	if err != nil {
		t.Fatalf("Revisions failed: %v", err)
	}
	revPage := revRes.Items[0].Data.(app.Page[Commit])
	if len(revPage.Items) != 2 || revPage.HasMore {
		t.Fatalf("expected 2 revisions with HasMore=false, got %+v", revPage)
	}

	fixture.pages["Broken"] = wirePage{Title: "Broken", ContentBase64: "%%%not-base64%%%"}
	if _, err := service.View(context.Background(), "Broken"); err == nil || app.Failure(err).Code != app.ServerError {
		t.Fatalf("expected ServerError for invalid base64, got %v", err)
	}

	fixture.forcedStatus = http.StatusForbidden
	if _, err := service.List(context.Background(), Filter{Page: 1, Limit: 30}); err == nil || app.Failure(err).Code != app.PermissionDenied {
		t.Fatalf("expected PermissionDenied for HTTP 403, got %v", err)
	}
}

// TestWikiCreateEditDeleteLifecycle 验证创建、保正文编辑、冲突保护、删除与版本门控。
// 特别验证只修改标题时应用层自动回填原正文 Base64，且不兼容版本在写前零写入拦截。
func TestWikiCreateEditDeleteLifecycle(t *testing.T) {
	fixture, service := newWikiFixture(t)
	ctx := context.Background()

	title := "Runbook"
	content := "# Operations\nLine 2"
	msg := "initial create"
	createPlan, err := service.Prepare(ctx, Request{
		Operation: "wiki.create",
		Title:     &title,
		Content:   &content,
		Message:   &msg,
	})
	if err != nil {
		t.Fatalf("Prepare create failed: %v", err)
	}
	if fixture.writes != 0 {
		t.Fatalf("expected zero writes during Prepare, got %d", fixture.writes)
	}
	createRes, err := service.Commit(ctx, createPlan)
	if err != nil || createRes.Status != app.Success {
		t.Fatalf("Commit create failed: res=%+v err=%v", createRes, err)
	}
	if _, err := service.Prepare(ctx, Request{Operation: "wiki.create", Title: &title, Content: &content}); err == nil || app.Failure(err).Code != app.Conflict {
		t.Fatalf("expected Conflict on duplicate create, got %v", err)
	}

	newTitle := "Service Runbook"
	editMsg := "rename only"
	editPlan, err := service.Prepare(ctx, Request{
		Operation: "wiki.edit",
		Page:      "Runbook",
		Title:     &newTitle,
		Message:   &editMsg,
	})
	if err != nil {
		t.Fatalf("Prepare edit failed: %v", err)
	}
	editRes, err := service.Commit(ctx, editPlan)
	if err != nil || editRes.Status != app.Success {
		t.Fatalf("Commit edit failed: res=%+v err=%v", editRes, err)
	}
	updatedRaw, ok := fixture.pages[newTitle]
	if !ok {
		t.Fatalf("expected renamed page %q in fixture", newTitle)
	}
	decoded, err := base64.StdEncoding.DecodeString(updatedRaw.ContentBase64)
	if err != nil || string(decoded) != content {
		t.Fatalf("expected preserved content %q after title-only edit, got %q (err=%v)", content, string(decoded), err)
	}

	stalePlan, err := service.Prepare(ctx, Request{
		Operation: "wiki.edit",
		Page:      newTitle,
		Message:   &editMsg,
	})
	if err != nil {
		t.Fatalf("Prepare stale plan failed: %v", err)
	}
	fixture.mu.Lock()
	mutated := fixture.pages[newTitle]
	mutated.LastCommit.SHA = "external-change"
	fixture.pages[newTitle] = mutated
	fixture.mu.Unlock()
	staleRes, err := service.Commit(ctx, stalePlan)
	if err != nil || staleRes.Status != app.Failed || staleRes.Items[0].Error.Code != app.PreconditionChanged {
		t.Fatalf("expected PreconditionChanged on stale edit, got res=%+v err=%v", staleRes, err)
	}

	deletePlan, err := service.Prepare(ctx, Request{
		Operation: "wiki.delete",
		Page:      newTitle,
	})
	if err != nil {
		t.Fatalf("Prepare delete failed: %v", err)
	}
	preview, err := deletePlan.Preview()
	if err != nil || preview.Before == nil || preview.Before.Title != newTitle {
		t.Fatalf("unexpected delete preview: %+v err=%v", preview, err)
	}
	deleteRes, err := service.Commit(ctx, deletePlan)
	if err != nil || deleteRes.Status != app.Success {
		t.Fatalf("Commit delete failed: res=%+v err=%v", deleteRes, err)
	}
	if _, err := service.Commit(ctx, deletePlan); err == nil || app.Failure(err).Code != app.Conflict {
		t.Fatalf("expected Conflict on repeated Commit, got %v", err)
	}

	writesBeforeGate := fixture.writes
	oldVerService := service
	oldVerService.Version = compat.Parse("1.21.11")
	if _, err := oldVerService.Prepare(ctx, Request{Operation: "wiki.create", Title: &title, Content: &content}); err == nil || app.Failure(err).Code != app.CompatibilityError {
		t.Fatalf("expected CompatibilityError for 1.21.11, got %v", err)
	}
	unknownVerService := service
	unknownVerService.Version = compat.Parse("")
	if _, err := unknownVerService.Prepare(ctx, Request{Operation: "wiki.create", Title: &title, Content: &content}); err == nil || app.Failure(err).Code != app.VersionUnknown {
		t.Fatalf("expected VersionUnknown for empty version, got %v", err)
	}
	if fixture.writes != writesBeforeGate {
		t.Fatalf("expected zero writes on version gate rejection")
	}

	fixture.forcedStatus = http.StatusMethodNotAllowed
	if _, err := service.List(ctx, Filter{Page: 1, Limit: 30}); err == nil || app.Failure(err).Code != app.CompatibilityError {
		t.Fatalf("expected CompatibilityError for HTTP 405, got %v", err)
	}
}

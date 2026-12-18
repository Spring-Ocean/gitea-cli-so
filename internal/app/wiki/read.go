package wiki

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/write"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
	"github.com/Spring-Ocean/gitea-cli-so/internal/gitea"
)

// wireRevisions 解码 Gitea /wiki/revisions/{pageName} 的提交列表与总数声明。
// 不同版本返回的 count 仅作辅助分页参考，实际迭代仍受 10000 项边界限制。
type wireRevisions struct {
	Commits []Commit `json:"commits"`
	Count   int64    `json:"count"`
}

// List 读取仓库 Wiki 页面摘要列表，支持关键词子串筛选与有界分页。
// 搜索模式下会先读取有界全集再本地过滤分页，避免只过滤当前页导致漏项。
func (s Service) List(ctx context.Context, filter Filter) (app.Result, error) {
	if filter.Page < 1 || filter.Limit < 1 || filter.Limit > 100 || filter.Page > int(^uint(0)>>1)/filter.Limit {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Use page >= 1 and limit between 1 and 100.", nil)
	}
	connection, err := s.Open(ctx, true)
	if err != nil {
		return app.Result{}, err
	}
	defer connection.Close()

	page, limit, all := filter.Page, filter.Limit, filter.All
	if filter.Search != "" {
		page, limit, all = 1, 100, true
	}
	found, err := gitea.Pages[Meta](ctx, connection.Client, connection.Base+"/wiki/pages", nil, page, limit, all)
	if err != nil {
		return app.Result{}, s.Version.ClassifyError(compat.CapWikiCRUD, err)
	}
	if filter.Search != "" {
		needle := strings.ToLower(filter.Search)
		values := []Meta{}
		for _, value := range found.Items {
			haystack := strings.ToLower(value.Title + "\n" + value.SubURL)
			if strings.Contains(haystack, needle) {
				values = append(values, value)
			}
		}
		start := (filter.Page - 1) * filter.Limit
		if start > len(values) {
			start = len(values)
		}
		end := len(values)
		if !filter.All && start+filter.Limit < end {
			end = start + filter.Limit
		}
		found = app.Page[Meta]{
			Items:   values[start:end],
			Page:    filter.Page,
			Limit:   filter.Limit,
			HasMore: end < len(values),
		}
	}
	return app.NewResult(connection.Target.Context(), []app.Item{{
		Target: connection.Target.Repository,
		Status: app.Success,
		Data:   found,
	}}, nil), nil
}

// View 读取单个 Wiki 页面并自动将 content_base64 解码为明文 UTF-8。
// 页面不存在返回 NOT_FOUND，仓库未启用 Wiki 或无权限返回 PERMISSION_DENIED。
func (s Service) View(ctx context.Context, pageName string) (app.Result, error) {
	if !validPageName(pageName) {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Provide a valid wiki page name.", nil)
	}
	connection, err := s.Open(ctx, true)
	if err != nil {
		return app.Result{}, err
	}
	defer connection.Close()

	page, err := get(ctx, connection, s.Version, pageName)
	if err != nil {
		return app.Result{}, err
	}
	return app.NewResult(connection.Target.Context(), []app.Item{{
		Target: pageName,
		Status: app.Success,
		Data:   page,
	}}, nil), nil
}

// Revisions 分页读取指定 Wiki 页面的历史提交记录。
// 支持 all=true 扫描多页，但严格限制 10000 项上限并检测重复页响应。
func (s Service) Revisions(ctx context.Context, pageName string, page, limit int, all bool) (app.Result, error) {
	if !validPageName(pageName) {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Provide a valid wiki page name.", nil)
	}
	if page < 1 || limit < 1 || limit > 100 || page > int(^uint(0)>>1)/limit {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Use page >= 1 and limit between 1 and 100.", nil)
	}
	connection, err := s.Open(ctx, true)
	if err != nil {
		return app.Result{}, err
	}
	defer connection.Close()

	path := connection.Base + "/wiki/revisions/" + escapePageName(pageName)
	commits := []Commit{}
	seen := map[string]bool{}
	currentPage := page
	hasMore := false

	for {
		query := url.Values{
			"page":  {strconv.Itoa(currentPage)},
			"limit": {strconv.Itoa(limit)},
		}
		response, err := connection.Client.Do(ctx, gitea.Request{Path: path, Query: query})
		if err != nil {
			return app.Result{}, s.Version.ClassifyError(compat.CapWikiCRUD, err)
		}
		nextLink := strings.Contains(response.Header.Get("Link"), `rel="next"`)
		var payload wireRevisions
		if err := gitea.Decode(response, &payload); err != nil {
			return app.Result{}, s.Version.ClassifyError(compat.CapWikiCRUD, err)
		}
		current := payload.Commits
		if all && len(current) > 0 {
			encoded, err := json.Marshal(current)
			if err != nil {
				return app.Result{}, app.Wrap(app.ServerError, "Unable to track wiki revisions pagination.", err)
			}
			if seen[string(encoded)] {
				return app.Result{}, app.Wrap(app.ServerError, "The server repeated a revisions page; results are incomplete.", nil)
			}
			seen[string(encoded)] = true
		}
		commits = append(commits, current...)
		if payload.Count > 0 {
			hasMore = nextLink || int64(len(commits)) < payload.Count
		} else {
			hasMore = nextLink || len(current) == limit
		}
		if len(current) == 0 {
			hasMore = false
		}
		if len(commits) > 10000 || (len(commits) == 10000 && hasMore && all) {
			return app.Result{}, app.Wrap(app.ResponseTooLarge, "The scan reached 10000 items; results are incomplete. Narrow the query.", nil)
		}
		if !all || !hasMore {
			break
		}
		currentPage++
	}

	resultPage := app.Page[Commit]{
		Items:   commits,
		Page:    page,
		Limit:   limit,
		HasMore: hasMore,
	}
	return app.NewResult(connection.Target.Context(), []app.Item{{
		Target: pageName,
		Status: app.Success,
		Data:   resultPage,
	}}, nil), nil
}

// get 读取并解码单个 Wiki 页面，同时完成版本不兼容错误分类。
// 返回的 Page 包含完整明文正文与元数据，供只读查看和写前/写后核对复用。
func get(ctx context.Context, connection *write.Connection, version compat.Info, pageName string) (Page, error) {
	var raw wirePage
	path := connection.Base + "/wiki/page/" + escapePageName(pageName)
	if err := write.Read(ctx, connection.Client, path, &raw); err != nil {
		return Page{}, version.ClassifyError(compat.CapWikiCRUD, err)
	}
	return decodePage(raw)
}

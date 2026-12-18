package repository

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/auth"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
	target "github.com/Spring-Ocean/gitea-cli-so/internal/context"
	"github.com/Spring-Ocean/gitea-cli-so/internal/gitea"
)

// ContentEntry 描述远端仓库目录项或单文件的内容与元数据。
// 二进制文件会设置 IsBinary=true 并省略 Content，防止乱码进入调用方输出。
type ContentEntry struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	SHA         string `json:"sha"`
	Size        int64  `json:"size"`
	HTMLURL     string `json:"html_url,omitempty"`
	DownloadURL string `json:"download_url,omitempty"`
	Encoding    string `json:"encoding,omitempty"`
	Content     string `json:"content,omitempty"`
	IsBinary    bool   `json:"is_binary,omitempty"`
}

// ContentResult 区分单文件与目录列表两种 contents 响应形态。
// Kind 为 file 时填充 File；为 directory 时填充 Entries。
type ContentResult struct {
	Kind    string         `json:"kind"`
	Path    string         `json:"path"`
	Ref     string         `json:"ref,omitempty"`
	File    *ContentEntry  `json:"file,omitempty"`
	Entries []ContentEntry `json:"entries,omitempty"`
}

// RawResult 描述远端原始文件的读取或落盘结果。
// 文本超出限制时 Truncated=true 并按合法 UTF-8 边界截断；二进制仅保留标记。
type RawResult struct {
	Path       string `json:"path"`
	Ref        string `json:"ref,omitempty"`
	Bytes      int    `json:"bytes,omitempty"`
	Content    string `json:"content,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	IsBinary   bool   `json:"is_binary,omitempty"`
	OutputFile string `json:"output_file,omitempty"`
}

// TreeEntry 描述 Git 目录树中的单个文件、目录或子模块节点。
// Mode 与 Type 保留 Gitea Git Tree 原始字段值。
type TreeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	SHA  string `json:"sha"`
	Size int64  `json:"size,omitempty"`
	URL  string `json:"url,omitempty"`
}

// TreeResult 保存指定提交或分支的目录树条目与分页边界。
// Truncated 反映 Git 树本身或服务端返回是否已截断。
type TreeResult struct {
	SHA       string      `json:"sha"`
	Ref       string      `json:"ref"`
	Recursive bool        `json:"recursive"`
	Truncated bool        `json:"truncated,omitempty"`
	Page      int         `json:"page"`
	Limit     int         `json:"limit"`
	HasMore   bool        `json:"has_more"`
	Entries   []TreeEntry `json:"entries"`
}

// CompareResult 保存两个引用对比后的提交分页与变更文件摘要。
// Commits 按当前请求页切片返回，Files 保留变更文件清单。
type CompareResult struct {
	Base         string           `json:"base"`
	Head         string           `json:"head"`
	TotalCommits int64            `json:"total_commits"`
	Page         int              `json:"page"`
	Limit        int              `json:"limit"`
	HasMore      bool             `json:"has_more"`
	Commits      []map[string]any `json:"commits"`
	Files        []map[string]any `json:"files,omitempty"`
}

type wireContent struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	SHA         string `json:"sha"`
	Size        int64  `json:"size"`
	HTMLURL     string `json:"html_url"`
	DownloadURL string `json:"download_url"`
	Encoding    string `json:"encoding"`
	Content     string `json:"content"`
}

type wireTree struct {
	SHA        string      `json:"sha"`
	Tree       []TreeEntry `json:"tree"`
	Truncated  bool        `json:"truncated"`
	TotalCount int64       `json:"total_count"`
}

type wireCompare struct {
	TotalCommits int64            `json:"total_commits"`
	Commits      []map[string]any `json:"commits"`
	Files        []map[string]any `json:"files"`
}

// repoBasePath 校验仓库上下文并构造 API 相对路径前缀。
// 所有只读代码服务复用同一路径构造，避免拼接出未转义的 owner/repo。
func repoBasePath(t target.Target) (string, error) {
	if !target.ValidRepository(t.Repository) {
		return "", app.Wrap(app.ContextRequired, "A valid owner/repo target is required.", nil)
	}
	parts := strings.Split(t.Repository, "/")
	return "/repos/" + url.PathEscape(parts[0]) + "/" + url.PathEscape(parts[1]), nil
}

// sanitizeRepoPath 规范化并转义仓库内相对路径，拒绝路径穿越与绝对 URL。
// allowRoot 为 true 时允许空串、"/" 或 "." 解析为仓库根目录。
func sanitizeRepoPath(raw string, allowRoot bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "/" || trimmed == "." {
		if allowRoot {
			return "", nil
		}
		return "", app.Wrap(app.InvalidArgument, "Provide a valid file path inside the repository.", nil)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return "", app.Wrap(app.InvalidArgument, "Repository file paths cannot be absolute URLs.", nil)
	}
	if strings.ContainsAny(trimmed, "?#\\") {
		return "", app.Wrap(app.InvalidArgument, "Repository file paths cannot contain ?, #, or backslashes.", nil)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return "", app.Wrap(app.InvalidArgument, "Repository file paths cannot contain control characters.", nil)
		}
	}
	cleaned := strings.Trim(trimmed, "/")
	if cleaned == "" {
		if allowRoot {
			return "", nil
		}
		return "", app.Wrap(app.InvalidArgument, "Provide a valid file path inside the repository.", nil)
	}
	segments := strings.Split(cleaned, "/")
	escaped := make([]string, 0, len(segments))
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return "", app.Wrap(app.InvalidArgument, "Repository file paths cannot contain empty, '.', or '..' segments.", nil)
		}
		escaped = append(escaped, url.PathEscape(segment))
	}
	return strings.Join(escaped, "/"), nil
}

// validRef 校验分支名、标签名或提交 SHA 是否安全，防止路径穿越或伪造对比范围。
// 允许含斜杠的分支名（如 feature/foo），但拒绝空白、控制字符、反斜杠与连续点号。
func validRef(ref string) bool {
	if ref == "" || strings.TrimSpace(ref) != ref {
		return false
	}
	lower := strings.ToLower(ref)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return false
	}
	if strings.Contains(ref, "..") || strings.ContainsAny(ref, "\\ \t\r\n") {
		return false
	}
	for _, r := range ref {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, segment := range strings.Split(ref, "/") {
		if segment == "" || segment == "." {
			return false
		}
	}
	return true
}

// escapeRefPath 对 Git 引用名逐段转义，保留分支名中的斜杠分隔结构。
// 调用方须先通过 validRef 校验输入，防止出现空段或相对段。
func escapeRefPath(ref string) string {
	segments := strings.Split(ref, "/")
	escaped := make([]string, 0, len(segments))
	for _, segment := range segments {
		escaped = append(escaped, url.PathEscape(segment))
	}
	return strings.Join(escaped, "/")
}

// isBinaryBytes 检测字节序列是否包含 NUL 字节或非法 UTF-8 编码。
// 用于拦截二进制文件进入文本渲染，避免终端或 MCP 收到不可读字节流。
func isBinaryBytes(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
}

// trimUTF8Prefix 按字节上限截断字节序列并回退到完整 UTF-8 字符边界。
// 若截断后尾部仅剩半个多字节字符，继续向前收缩直至成为合法 UTF-8。
func trimUTF8Prefix(data []byte, limit int) string {
	if len(data) > limit {
		data = data[:limit]
	}
	for len(data) > 0 && !utf8.Valid(data) {
		data = data[:len(data)-1]
	}
	return string(data)
}

// toContentEntry 将 wireContent 转换为业务输出条目，并对 Base64 文本执行透明解码。
// 二进制文件保留元数据和 IsBinary=true，不将解码后的原始二进制放进 Content。
func toContentEntry(raw wireContent) (ContentEntry, error) {
	entry := ContentEntry{
		Type:        raw.Type,
		Name:        raw.Name,
		Path:        raw.Path,
		SHA:         raw.SHA,
		Size:        raw.Size,
		HTMLURL:     raw.HTMLURL,
		DownloadURL: raw.DownloadURL,
		Encoding:    raw.Encoding,
	}
	if raw.Encoding == "base64" && raw.Content != "" {
		normalized := strings.NewReplacer("\r", "", "\n", "").Replace(raw.Content)
		decoded, err := base64.StdEncoding.DecodeString(normalized)
		if err != nil {
			return ContentEntry{}, app.Wrap(app.ServerError, "The server returned invalid Base64 file content.", err)
		}
		if isBinaryBytes(decoded) {
			entry.IsBinary = true
		} else {
			entry.Content = string(decoded)
		}
	} else if raw.Content != "" {
		if isBinaryBytes([]byte(raw.Content)) {
			entry.IsBinary = true
		} else {
			entry.Content = raw.Content
		}
	}
	return entry, nil
}

// Content 读取远端仓库指定路径的文件元数据／明文内容或目录条目列表。
// 无需本地 Git 仓库即可使用，ref 为空时由服务端使用仓库默认分支。
func Content(ctx context.Context, authentication auth.Service, t target.Target, version compat.Info, repoPath, ref string) (app.Result, error) {
	base, err := repoBasePath(t)
	if err != nil {
		return app.Result{}, err
	}
	escapedPath, err := sanitizeRepoPath(repoPath, true)
	if err != nil {
		return app.Result{}, err
	}
	if ref != "" && !validRef(ref) {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Provide a valid branch, tag, or commit reference.", nil)
	}
	client, resolved, err := authentication.Open(ctx, t, true)
	if err != nil {
		return app.Result{}, err
	}
	defer client.Close()

	apiPath := base + "/contents"
	if escapedPath != "" {
		apiPath += "/" + escapedPath
	}
	var query url.Values
	if ref != "" {
		query = url.Values{"ref": {ref}}
	}
	response, err := client.Do(ctx, gitea.Request{Path: apiPath, Query: query})
	if err != nil {
		return app.Result{}, version.ClassifyError(compat.CapRepoCodeRead, err)
	}
	bodyBytes, readErr := readBoundedJSONBytes(response)
	if readErr != nil {
		return app.Result{}, version.ClassifyError(compat.CapRepoCodeRead, readErr)
	}

	trimmed := bytes.TrimSpace(bodyBytes)
	displayPath := strings.Trim(strings.TrimSpace(repoPath), "/")
	if displayPath == "." {
		displayPath = ""
	}
	resultData := ContentResult{
		Path: displayPath,
		Ref:  ref,
	}
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var rawList []wireContent
		if err := json.Unmarshal(trimmed, &rawList); err != nil {
			return app.Result{}, app.Wrap(app.ServerError, "The server returned invalid directory content JSON.", err)
		}
		entries := make([]ContentEntry, 0, len(rawList))
		for _, item := range rawList {
			entry, err := toContentEntry(item)
			if err != nil {
				return app.Result{}, err
			}
			entries = append(entries, entry)
		}
		resultData.Kind = "directory"
		resultData.Entries = entries
	} else {
		var rawFile wireContent
		if err := json.Unmarshal(trimmed, &rawFile); err != nil {
			return app.Result{}, app.Wrap(app.ServerError, "The server returned invalid file content JSON.", err)
		}
		entry, err := toContentEntry(rawFile)
		if err != nil {
			return app.Result{}, err
		}
		resultData.Kind = "file"
		resultData.File = &entry
	}

	return app.NewResult(resolved.Context(), []app.Item{{
		Target: resolved.Repository,
		Status: app.Success,
		Data:   resultData,
	}}, nil), nil
}

// readBoundedJSONBytes 校验 HTTP 状态并读取完整 JSON 响应体后关闭流。
// 保留 HTTP 错误类别以便上层做版本不兼容分类。
func readBoundedJSONBytes(response *gitea.Response) ([]byte, error) {
	defer response.Body.Close()
	if err := gitea.StatusError(response.StatusCode); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, app.Failure(err)
	}
	return data, nil
}

// Raw 读取远端仓库原始文件；指定 outputFile 时执行不覆盖落盘，否则返回有界 UTF-8 文本。
// 二进制内容在非落盘模式下返回 IsBinary=true，提示调用方通过文件下载获取。
func Raw(ctx context.Context, authentication auth.Service, t target.Target, version compat.Info, repoPath, ref, outputFile string, maxBytes int64) (app.Result, error) {
	base, err := repoBasePath(t)
	if err != nil {
		return app.Result{}, err
	}
	escapedPath, err := sanitizeRepoPath(repoPath, false)
	if err != nil {
		return app.Result{}, err
	}
	if ref != "" && !validRef(ref) {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Provide a valid branch, tag, or commit reference.", nil)
	}
	if maxBytes <= 0 {
		maxBytes = 256 << 10
	}
	if outputFile != "" && authentication.HTTPOptions.MaxResponseBytes == 0 {
		authentication.HTTPOptions.MaxResponseBytes = 64 << 20
	}
	client, resolved, err := authentication.Open(ctx, t, true)
	if err != nil {
		return app.Result{}, err
	}
	defer client.Close()

	var query url.Values
	if ref != "" {
		query = url.Values{"ref": {ref}}
	}
	response, err := client.Do(ctx, gitea.Request{
		Path:  base + "/raw/" + escapedPath,
		Query: query,
	})
	if err != nil {
		return app.Result{}, version.ClassifyError(compat.CapRepoCodeRead, err)
	}
	defer response.Body.Close()
	if err := gitea.StatusError(response.StatusCode); err != nil {
		return app.Result{}, version.ClassifyError(compat.CapRepoCodeRead, err)
	}

	displayPath := strings.Trim(strings.TrimSpace(repoPath), "/")
	if outputFile != "" {
		if err := gitea.Download(ctx, response.Body, outputFile); err != nil {
			return app.Result{}, err
		}
		return app.NewResult(resolved.Context(), []app.Item{{
			Target: displayPath,
			Status: app.Success,
			Data: RawResult{
				Path:       displayPath,
				Ref:        ref,
				OutputFile: outputFile,
			},
		}}, nil), nil
	}

	data, readErr := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if readErr != nil {
		return app.Result{}, app.Failure(readErr)
	}
	truncated := int64(len(data)) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	resultData := RawResult{
		Path:      displayPath,
		Ref:       ref,
		Truncated: truncated,
	}
	if bytes.IndexByte(data, 0) >= 0 {
		resultData.IsBinary = true
	} else {
		text := trimUTF8Prefix(data, len(data))
		if len(text) == 0 && len(data) > 0 {
			resultData.IsBinary = true
		} else if !truncated && !utf8.Valid(data) {
			resultData.IsBinary = true
		} else {
			resultData.Content = text
			resultData.Bytes = len(text)
		}
	}

	return app.NewResult(resolved.Context(), []app.Item{{
		Target: displayPath,
		Status: app.Success,
		Data:   resultData,
	}}, nil), nil
}

// Tree 读取远端仓库 Git 目录树，支持 recursive 递归与有界分页。
// ref 为空时先读取仓库默认分支，不依赖本地工作区或系统 Git。
func Tree(ctx context.Context, authentication auth.Service, t target.Target, version compat.Info, ref string, recursive bool, page, limit int) (app.Result, error) {
	base, err := repoBasePath(t)
	if err != nil {
		return app.Result{}, err
	}
	if page < 1 || limit < 1 || limit > 100 {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Use page >= 1 and limit between 1 and 100.", nil)
	}
	if ref != "" && !validRef(ref) {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Provide a valid branch, tag, or commit reference.", nil)
	}
	client, resolved, err := authentication.Open(ctx, t, true)
	if err != nil {
		return app.Result{}, err
	}
	defer client.Close()

	if ref == "" {
		repoResp, repoErr := client.Do(ctx, gitea.Request{Path: base})
		if repoErr != nil {
			return app.Result{}, version.ClassifyError(compat.CapRepoCodeRead, repoErr)
		}
		var meta struct {
			DefaultBranch string `json:"default_branch"`
		}
		if decodeErr := gitea.Decode(repoResp, &meta); decodeErr != nil {
			return app.Result{}, version.ClassifyError(compat.CapRepoCodeRead, decodeErr)
		}
		if meta.DefaultBranch == "" {
			return app.Result{}, app.Wrap(app.NotFound, "The repository has no default branch. Specify a ref explicitly.", nil)
		}
		ref = meta.DefaultBranch
	}

	query := url.Values{
		"page":     {strconv.Itoa(page)},
		"per_page": {strconv.Itoa(limit)},
	}
	if recursive {
		query.Set("recursive", "true")
	}
	response, err := client.Do(ctx, gitea.Request{
		Path:  base + "/git/trees/" + escapeRefPath(ref),
		Query: query,
	})
	if err != nil {
		return app.Result{}, version.ClassifyError(compat.CapRepoCodeRead, err)
	}
	var payload wireTree
	if err := gitea.Decode(response, &payload); err != nil {
		return app.Result{}, version.ClassifyError(compat.CapRepoCodeRead, err)
	}

	entries := payload.Tree
	hasMore := false
	if len(entries) > limit {
		start := (page - 1) * limit
		if start > len(entries) {
			start = len(entries)
		}
		end := start + limit
		if end > len(entries) {
			end = len(entries)
		}
		hasMore = end < len(entries)
		entries = entries[start:end]
	} else if payload.TotalCount > 0 {
		hasMore = int64((page-1)*limit+len(entries)) < payload.TotalCount
	} else {
		hasMore = len(entries) == limit
	}

	return app.NewResult(resolved.Context(), []app.Item{{
		Target: resolved.Repository,
		Status: app.Success,
		Data: TreeResult{
			SHA:       payload.SHA,
			Ref:       ref,
			Recursive: recursive,
			Truncated: payload.Truncated,
			Page:      page,
			Limit:     limit,
			HasMore:   hasMore,
			Entries:   entries,
		},
	}}, nil), nil
}

// Compare 对比两个 Git 引用之间的提交差异与变更文件，并对提交列表做有界分页。
// 分别对 base 与 head 做安全编码，拒绝路径穿越和无效引用格式。
func Compare(ctx context.Context, authentication auth.Service, t target.Target, version compat.Info, baseRef, headRef string, page, limit int) (app.Result, error) {
	base, err := repoBasePath(t)
	if err != nil {
		return app.Result{}, err
	}
	if !validRef(baseRef) || !validRef(headRef) {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Provide valid base and head references for comparison.", nil)
	}
	if page < 1 || limit < 1 || limit > 100 {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Use page >= 1 and limit between 1 and 100.", nil)
	}
	client, resolved, err := authentication.Open(ctx, t, true)
	if err != nil {
		return app.Result{}, err
	}
	defer client.Close()

	path := base + "/compare/" + escapeRefPath(baseRef) + "..." + escapeRefPath(headRef)
	response, err := client.Do(ctx, gitea.Request{Path: path})
	if err != nil {
		return app.Result{}, version.ClassifyError(compat.CapRepoCompare, err)
	}
	var payload wireCompare
	if err := gitea.Decode(response, &payload); err != nil {
		return app.Result{}, version.ClassifyError(compat.CapRepoCompare, err)
	}

	commits := payload.Commits
	if commits == nil {
		commits = []map[string]any{}
	}
	start := (page - 1) * limit
	if start > len(commits) {
		start = len(commits)
	}
	end := start + limit
	if end > len(commits) {
		end = len(commits)
	}
	hasMore := end < len(commits)

	return app.NewResult(resolved.Context(), []app.Item{{
		Target: baseRef + "..." + headRef,
		Status: app.Success,
		Data: CompareResult{
			Base:         baseRef,
			Head:         headRef,
			TotalCommits: payload.TotalCommits,
			Page:         page,
			Limit:        limit,
			HasMore:      hasMore,
			Commits:      commits[start:end],
			Files:        payload.Files,
		},
	}}, nil), nil
}

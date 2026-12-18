// Package wiki 实现仓库 Wiki 的只读查询、修订历史与受确认的创建／编辑／删除服务。
// 所有正文在应用边界完成 UTF-8 与 Base64 透明转换，CLI、TUI 与 MCP 共用同一服务与版本门控。
package wiki

import (
	"encoding/base64"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/write"
)

// CommitUser 描述 Wiki 修订记录中的作者或提交者信息。
// 字段名遵循 Gitea WikiCommitUser 契约，保留原始时间字符串。
type CommitUser struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
	Date  string `json:"date,omitempty"`
}

// Commit 描述单次 Wiki 提交的哈希、说明与作者元数据。
// Commiter 保留 Gitea API 既有的字段拼写，以便各版本稳定解码。
type Commit struct {
	SHA      string     `json:"sha"`
	Message  string     `json:"message,omitempty"`
	Author   CommitUser `json:"author,omitempty"`
	Commiter CommitUser `json:"commiter,omitempty"`
}

// Meta 保存 Wiki 列表项的标题、链接与最近一次提交摘要。
// SubURL 用于标识含空格或特殊字符页面的实际远端路径键。
type Meta struct {
	Title      string `json:"title"`
	HTMLURL    string `json:"html_url,omitempty"`
	SubURL     string `json:"sub_url,omitempty"`
	LastCommit Commit `json:"last_commit,omitempty"`
}

// Page 保存单页 Wiki 的完整元数据与解码后的 UTF-8 明文正文。
// 不向外暴露原始 content_base64 字段，Content 字段自动接入终端安全 Markdown 渲染。
type Page struct {
	Title       string `json:"title"`
	HTMLURL     string `json:"html_url,omitempty"`
	SubURL      string `json:"sub_url,omitempty"`
	Content     string `json:"content"`
	Sidebar     string `json:"sidebar,omitempty"`
	Footer      string `json:"footer,omitempty"`
	CommitCount int64  `json:"commit_count,omitempty"`
	LastCommit  Commit `json:"last_commit,omitempty"`
}

// Filter 保存 Wiki 页面列表的本地关键词筛选与有界分页参数。
// 搜索时先完整有界读取再按标题或子路径过滤，不依赖未统一的服务端参数。
type Filter struct {
	Search string
	Page   int
	Limit  int
	All    bool
}

// Service 复用固定仓库上下文、认证与版本边界，提供 Wiki 读写能力。
// 写操作前必须通过 compat.CapWikiCRUD 校验与 Prepare 预览确认。
type Service struct {
	write.Service
}

// wirePage 仅用于解码 Gitea API 返回的含 Base64 字段的原始页面结构。
// 外部调用方应始终使用明文转换后的 Page，避免在入口层重复解码。
type wirePage struct {
	Title         string `json:"title"`
	HTMLURL       string `json:"html_url"`
	SubURL        string `json:"sub_url"`
	ContentBase64 string `json:"content_base64"`
	Sidebar       string `json:"sidebar"`
	Footer        string `json:"footer"`
	CommitCount   int64  `json:"commit_count"`
	LastCommit    Commit `json:"last_commit"`
}

// decodePage 将服务端返回的 Base64 正文解码为合法 UTF-8 明文 Page。
// 解码失败或包含非法 UTF-8 字节时返回 ServerError，不静默回传乱码或原始密文。
func decodePage(raw wirePage) (Page, error) {
	cleaned := strings.TrimSpace(raw.ContentBase64)
	decoded, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return Page{}, app.Wrap(app.ServerError, "The server returned invalid Base64 wiki content.", err)
	}
	if !utf8.Valid(decoded) {
		return Page{}, app.Wrap(app.ServerError, "The wiki page content is not valid UTF-8 text.", nil)
	}
	return Page{
		Title:       raw.Title,
		HTMLURL:     raw.HTMLURL,
		SubURL:      raw.SubURL,
		Content:     string(decoded),
		Sidebar:     raw.Sidebar,
		Footer:      raw.Footer,
		CommitCount: raw.CommitCount,
		LastCommit:  raw.LastCommit,
	}, nil
}

// validPageName 校验 Wiki 页面名称或标识是否安全合法。
// 拒绝空串、控制字符、反斜杠、绝对 URL 前缀及含 . 或 .. 的路径穿越段。
func validPageName(name string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(name))
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return false
		}
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// escapePageName 对 Wiki 页面名称做单路径段 URL 转义。
// 保留空格、中文与斜杠的精确语义，防止被错误解析成多级路由。
func escapePageName(name string) string {
	return url.PathEscape(name)
}

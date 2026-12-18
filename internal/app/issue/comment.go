package issue

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
	"github.com/Spring-Ocean/gitea-cli-so/internal/gitea"
)

// VerifyCommentOwnership 读取单条评论并核对其确属当前仓库的目标 Issue 或 PR。
// 优先解析 issue_url 尾部编号；若旧版缺失该字段，则扫描目标评论列表进行兜底核对。
func VerifyCommentOwnership(ctx context.Context, client *gitea.Client, base string, number, commentID int64) (map[string]any, error) {
	if commentID < 1 {
		return nil, app.Wrap(app.InvalidArgument, "Comment IDs must be positive integers.", nil)
	}
	response, err := client.Do(ctx, gitea.Request{
		Path: base + "/issues/comments/" + strconv.FormatInt(commentID, 10),
	})
	if err != nil {
		return nil, err
	}
	var comment map[string]any
	if err := gitea.Decode(response, &comment); err != nil {
		return nil, err
	}
	if issueURL, ok := comment["issue_url"].(string); ok && strings.TrimSpace(issueURL) != "" {
		trimmed := strings.TrimRight(strings.TrimSpace(issueURL), "/")
		lastSlash := strings.LastIndex(trimmed, "/")
		if lastSlash >= 0 {
			parsed, parseErr := strconv.ParseInt(trimmed[lastSlash+1:], 10, 64)
			if parseErr == nil {
				if parsed != number {
					return nil, app.Wrap(app.Conflict, "The comment does not belong to the specified issue or pull request.", nil)
				}
				return comment, nil
			}
		}
	}

	page, err := gitea.Pages[Comment](ctx, client, base+"/issues/"+strconv.FormatInt(number, 10)+"/comments", nil, 1, 100, true)
	if err != nil {
		return nil, err
	}
	for _, item := range page.Items {
		if item.ID == commentID {
			return comment, nil
		}
	}
	return nil, app.Wrap(app.Conflict, "The comment does not belong to the specified issue or pull request.", nil)
}

// copyCommentMap 对评论快照进行深拷贝，防止预览对象反向修改计划内数据。
// 若编码失败返回 nil，不影响未携带评论预览的其他操作。
func copyCommentMap(comment map[string]any) map[string]any {
	if comment == nil {
		return nil
	}
	encoded, err := json.Marshal(comment)
	if err != nil {
		return nil
	}
	var copy map[string]any
	if err := json.Unmarshal(encoded, &copy); err != nil {
		return nil
	}
	return copy
}

// deleteComment 发送单次评论删除请求并完成版本不兼容错误分类。
// 不重试 DELETE；响应体关闭失败或非预期状态返回 ResultUnknown 或对应错误。
func deleteComment(ctx context.Context, client *gitea.Client, version compat.Info, base string, commentID int64) error {
	path := base + "/issues/comments/" + strconv.FormatInt(commentID, 10)
	response, err := client.Do(ctx, gitea.Request{
		Method: http.MethodDelete,
		Path:   path,
	})
	if err != nil {
		return version.ClassifyError(compat.CapCommentManage, err)
	}
	closeErr := response.Body.Close()
	statusErr := gitea.StatusError(response.StatusCode)
	if statusErr != nil {
		return version.ClassifyError(compat.CapCommentManage, statusErr)
	}
	if closeErr != nil {
		return app.Wrap(app.ResultUnknown, "The comment delete response was interrupted.", closeErr)
	}
	return nil
}

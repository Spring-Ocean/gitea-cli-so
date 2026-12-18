package pullrequest

import (
	"context"
	"io"
	"strconv"
	"unicode/utf8"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
	"github.com/Spring-Ocean/gitea-cli-so/internal/gitea"
)

// DiffResult 描述 PR 的 Diff 或 Patch 读取及落盘结果。
// 超出文本上限时 Truncated=true 并按合法 UTF-8 字符边界截断。
type DiffResult struct {
	Number     int64  `json:"number"`
	Format     string `json:"format"`
	Bytes      int    `json:"bytes,omitempty"`
	Content    string `json:"content,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	OutputFile string `json:"output_file,omitempty"`
}

// Diff 读取指定 PR 的统一 diff 或 patch 内容，支持流式不覆盖落盘或有界文本返回。
// 传入普通 Issue 编号时拒绝并返回 RESOURCE_TYPE_MISMATCH。
func (s Service) Diff(ctx context.Context, number int64, format, outputFile string, maxBytes int64) (app.Result, error) {
	if format == "" {
		format = "diff"
	}
	if format != "diff" && format != "patch" {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Format must be diff or patch.", nil)
	}
	if maxBytes <= 0 {
		maxBytes = 256 << 10
	}
	if outputFile != "" && s.Auth.HTTPOptions.MaxResponseBytes == 0 {
		s.Auth.HTTPOptions.MaxResponseBytes = 64 << 20
	}
	connection, err := s.Open(ctx, true)
	if err != nil {
		return app.Result{}, err
	}
	defer connection.Close()

	if _, err := get(ctx, connection, number); err != nil {
		return app.Result{}, err
	}

	path := connection.Base + "/pulls/" + strconv.FormatInt(number, 10) + "." + format
	response, err := connection.Client.Do(ctx, gitea.Request{Path: path})
	if err != nil {
		return app.Result{}, s.Version.ClassifyError(compat.CapPRDiff, err)
	}
	defer response.Body.Close()
	if err := gitea.StatusError(response.StatusCode); err != nil {
		return app.Result{}, s.Version.ClassifyError(compat.CapPRDiff, err)
	}

	targetName := strconv.FormatInt(number, 10)
	if outputFile != "" {
		if err := gitea.Download(ctx, response.Body, outputFile); err != nil {
			return app.Result{}, err
		}
		return app.NewResult(connection.Target.Context(), []app.Item{{
			Target: targetName,
			Status: app.Success,
			Data: DiffResult{
				Number:     number,
				Format:     format,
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
	for len(data) > 0 && !utf8.Valid(data) {
		data = data[:len(data)-1]
	}
	return app.NewResult(connection.Target.Context(), []app.Item{{
		Target: targetName,
		Status: app.Success,
		Data: DiffResult{
			Number:    number,
			Format:    format,
			Bytes:     len(data),
			Content:   string(data),
			Truncated: truncated,
		},
	}}, nil), nil
}

// ReviewComments 分页读取指定 PR 某次审查下的代码行级评论列表。
// 调用前先校验目标编号确为 PR 且 reviewID 为正整数。
func (s Service) ReviewComments(ctx context.Context, number, reviewID int64, page, limit int, all bool) (app.Result, error) {
	if reviewID < 1 {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Review IDs must be positive integers.", nil)
	}
	if page < 1 || limit < 1 || limit > 100 {
		return app.Result{}, app.Wrap(app.InvalidArgument, "Use page >= 1 and limit between 1 and 100.", nil)
	}
	connection, err := s.Open(ctx, true)
	if err != nil {
		return app.Result{}, err
	}
	defer connection.Close()

	if _, err := get(ctx, connection, number); err != nil {
		return app.Result{}, err
	}
	path := connection.Base + "/pulls/" + strconv.FormatInt(number, 10) + "/reviews/" + strconv.FormatInt(reviewID, 10) + "/comments"
	result, err := relatedPage(ctx, connection, path, page, limit, all)
	if err != nil {
		return app.Result{}, s.Version.ClassifyError(compat.CapPRReviewLineComment, err)
	}
	return result, nil
}

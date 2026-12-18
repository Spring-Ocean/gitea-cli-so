package wiki

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/write"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
	"github.com/Spring-Ocean/gitea-cli-so/internal/gitea"
)

// Commit 消费一次 Wiki 写入计划，在仓库写锁保护下重核前置状态并发送单次写请求。
// 重复提交返回 Conflict；写后回读或未知错误均不自动重试。
func (s Service) Commit(ctx context.Context, plan *Plan) (app.Result, error) {
	if plan == nil || !plan.consumed.CompareAndSwap(false, true) {
		return app.Result{}, app.Wrap(app.Conflict, "This wiki plan is missing or already consumed. Inspect the server and prepare again.", nil)
	}
	connection, err := s.Begin(ctx, plan.context, plan.revision)
	if err != nil {
		return app.Result{}, err
	}
	defer connection.Close()

	execution, status, runErr := s.execute(ctx, connection, plan)
	var cancelled error
	if errors.Is(ctx.Err(), context.Canceled) {
		cancelled = ctx.Err()
	}
	return app.NewResult(connection.Target.Context(), []app.Item{{
		Target: plan.request.Page,
		Status: status,
		Data:   execution,
		Error:  app.Failure(runErr),
	}}, cancelled), nil
}

// execute 按计划类型重核远端页面状态，执行创建、编辑或删除并记录结果。
// 编辑未提供 content 时自动回填当前远端正文，避免 Gitea 清空页面内容。
func (s Service) execute(ctx context.Context, connection *write.Connection, plan *Plan) (write.Execution, app.Status, error) {
	execution := write.Execution{Steps: []app.Item{}}
	request := plan.request

	switch request.Operation {
	case "wiki.create":
		_, err := get(ctx, connection, s.Version, *request.Title)
		if err == nil {
			return write.Step(execution, "preconditions", app.Wrap(app.Conflict, "A wiki page with this title was created after preview.", nil))
		}
		if app.Failure(err).HTTPStatus != http.StatusNotFound {
			return write.Step(execution, "preconditions", err)
		}
		payload := map[string]any{
			"title":          *request.Title,
			"content_base64": base64.StdEncoding.EncodeToString([]byte(*request.Content)),
		}
		if request.Message != nil {
			payload["message"] = *request.Message
		}
		var created wirePage
		err = write.Send(ctx, connection.Client, http.MethodPost, connection.Base+"/wiki/new", payload, &created)
		if err != nil {
			return write.Step(execution, "create", s.Version.ClassifyError(compat.CapWikiCRUD, err))
		}
		execution, _, err = write.Step(execution, "create", nil)
		if err != nil {
			return write.Step(execution, "result", err)
		}
		verified, readErr := get(ctx, connection, s.Version, *request.Title)
		if readErr != nil {
			return write.Step(execution, "verify", app.Wrap(app.ResultUnknown, "The wiki page write succeeded, but the created page could not be verified.", readErr))
		}
		execution.Resource = verified
		return write.Step(execution, "verify", nil)

	case "wiki.edit":
		current, err := get(ctx, connection, s.Version, request.Page)
		if err != nil {
			return write.Step(execution, "preconditions", err)
		}
		execution.Resource = current
		if !write.Same(current, plan.before) {
			return write.Step(execution, "preconditions", app.Wrap(app.PreconditionChanged, "The wiki page changed after preview. Read it again and prepare a new plan.", nil))
		}
		finalTitle := current.Title
		if request.Title != nil {
			finalTitle = *request.Title
		}
		finalContent := current.Content
		if request.Content != nil {
			finalContent = *request.Content
		}
		payload := map[string]any{
			"title":          finalTitle,
			"content_base64": base64.StdEncoding.EncodeToString([]byte(finalContent)),
		}
		if request.Message != nil {
			payload["message"] = *request.Message
		}
		var updated wirePage
		path := connection.Base + "/wiki/page/" + escapePageName(request.Page)
		err = write.Send(ctx, connection.Client, http.MethodPatch, path, payload, &updated)
		if err != nil {
			return write.Step(execution, "edit", s.Version.ClassifyError(compat.CapWikiCRUD, err))
		}
		execution, _, err = write.Step(execution, "edit", nil)
		if err != nil {
			return write.Step(execution, "result", err)
		}
		lookup := finalTitle
		if updated.SubURL != "" {
			lookup = updated.SubURL
		}
		verified, readErr := get(ctx, connection, s.Version, lookup)
		if readErr != nil {
			return write.Step(execution, "verify", app.Wrap(app.ResultUnknown, "The wiki page edit succeeded, but the updated page could not be verified.", readErr))
		}
		execution.Resource = verified
		return write.Step(execution, "verify", nil)

	case "wiki.delete":
		current, err := get(ctx, connection, s.Version, request.Page)
		if err != nil {
			return write.Step(execution, "preconditions", err)
		}
		execution.Resource = current
		if !write.Same(current, plan.before) {
			return write.Step(execution, "preconditions", app.Wrap(app.PreconditionChanged, "The wiki page changed after preview. Read it again and prepare a new plan.", nil))
		}
		path := connection.Base + "/wiki/page/" + escapePageName(request.Page)
		response, err := connection.Client.Do(ctx, gitea.Request{
			Method: http.MethodDelete,
			Path:   path,
		})
		if err != nil {
			return write.Step(execution, "delete", s.Version.ClassifyError(compat.CapWikiCRUD, err))
		}
		closeErr := response.Body.Close()
		statusErr := gitea.StatusError(response.StatusCode)
		if statusErr != nil {
			return write.Step(execution, "delete", s.Version.ClassifyError(compat.CapWikiCRUD, statusErr))
		}
		if closeErr != nil {
			return write.Step(execution, "delete", app.Wrap(app.ResultUnknown, "The wiki delete response was interrupted.", closeErr))
		}
		return write.Step(execution, "delete", nil)

	default:
		return write.Step(execution, "preconditions", app.Wrap(app.InvalidArgument, "Unknown wiki write operation.", nil))
	}
}

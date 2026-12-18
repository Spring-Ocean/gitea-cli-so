package wiki

import (
	"context"
	"encoding/json"
	"sync/atomic"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/compat"
)

// Request 描述一次 Wiki 创建、编辑或删除的明确写入意图。
// 指针字段区分未提供和空值；Content 始终为 UTF-8 明文，应用层负责 Base64 编码。
type Request struct {
	Operation string  `json:"operation"`
	Page      string  `json:"page,omitempty"`
	Title     *string `json:"title,omitempty"`
	Content   *string `json:"content,omitempty"`
	Message   *string `json:"message,omitempty"`
}

// Preview 展示 Wiki 写入的目标页面、前置状态与执行步骤供人机确认。
// Before 保留准备时刻的页面快照；修改返回副本不会影响实际提交计划。
type Preview struct {
	Context app.Context `json:"context"`
	Request Request     `json:"request"`
	Before  *Page       `json:"before,omitempty"`
	Steps   []string    `json:"steps"`
}

// Plan 持有一次不可变的 Wiki 写入意图、前置页面快照及配置修订标识。
// consumed 原子锁保证同一计划只能 Commit 一次，不能重复提交或改换参数。
type Plan struct {
	request  Request
	before   *Page
	context  app.Context
	revision string
	consumed atomic.Bool
}

// Preview 返回不含凭证的深拷贝预览结构，供 CLI 或 MCP 确认使用。
// 编码或拷贝失败时显式报错，禁止在无法展示完整变更时继续提交。
func (plan *Plan) Preview() (Preview, error) {
	value := Preview{
		Context: plan.context,
		Request: plan.request,
		Before:  plan.before,
		Steps:   []string{plan.request.Operation},
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return Preview{}, app.Wrap(app.IOError, "Unable to encode the wiki preview.", err)
	}
	var copy Preview
	if err := json.Unmarshal(encoded, &copy); err != nil {
		return Preview{}, app.Wrap(app.IOError, "Unable to copy the wiki preview.", err)
	}
	return copy, nil
}

// Prepare 校验版本门控、输入合法性与远端前置状态，生成待确认计划。
// 此过程只发只读预检请求，不产生任何 Wiki 写入副作用。
func (s Service) Prepare(ctx context.Context, input Request) (*Plan, error) {
	if err := s.Version.Require(compat.CapWikiCRUD); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return nil, app.Wrap(app.InvalidArgument, "Unable to isolate wiki input.", err)
	}
	var request Request
	if err := json.Unmarshal(encoded, &request); err != nil {
		return nil, app.Wrap(app.InvalidArgument, "Invalid wiki request.", err)
	}
	if err := validate(&request); err != nil {
		return nil, err
	}
	connection, err := s.Open(ctx, false)
	if err != nil {
		return nil, err
	}
	defer connection.Close()

	plan := &Plan{
		request:  request,
		context:  connection.Target.Context(),
		revision: s.Revision,
	}
	if request.Operation == "wiki.create" {
		_, readErr := get(ctx, connection, s.Version, *request.Title)
		if readErr == nil {
			return nil, app.Wrap(app.Conflict, "A wiki page already exists with this title. Use wiki edit instead.", nil)
		}
		if app.Failure(readErr).HTTPStatus != 404 {
			return nil, readErr
		}
		return plan, nil
	}

	current, readErr := get(ctx, connection, s.Version, request.Page)
	if readErr != nil {
		return nil, readErr
	}
	plan.before = &current
	return plan, nil
}

// validate 校验 Wiki 写入动作名、页面标识与必填变更字段。
// 新建要求合法标题与非 nil 正文；编辑至少包含标题、正文或提交说明之一。
func validate(request *Request) error {
	switch request.Operation {
	case "wiki.create":
		if request.Title == nil || !validPageName(*request.Title) {
			return app.Wrap(app.InvalidArgument, "Provide a valid wiki page title.", nil)
		}
		if request.Content == nil {
			return app.Wrap(app.InvalidArgument, "Provide wiki page content.", nil)
		}
		if request.Page == "" {
			request.Page = *request.Title
		}
		if !validPageName(request.Page) {
			return app.Wrap(app.InvalidArgument, "Provide a valid wiki page name.", nil)
		}
		return nil
	case "wiki.edit":
		if !validPageName(request.Page) {
			return app.Wrap(app.InvalidArgument, "Provide a valid wiki page name.", nil)
		}
		if request.Title == nil && request.Content == nil && request.Message == nil {
			return app.Wrap(app.InvalidArgument, "Provide at least one change: title, content, or message.", nil)
		}
		if request.Title != nil && !validPageName(*request.Title) {
			return app.Wrap(app.InvalidArgument, "Provide a valid new wiki page title.", nil)
		}
		return nil
	case "wiki.delete":
		if !validPageName(request.Page) {
			return app.Wrap(app.InvalidArgument, "Provide a valid wiki page name.", nil)
		}
		return nil
	default:
		return app.Wrap(app.InvalidArgument, "Unknown wiki write operation.", nil)
	}
}

// MemoryBytes 估算 Wiki 写入计划持有的序列化意图与前置快照大小，供 MCP 预算控制。
// 不返回凭证或原始句柄；编码失败时拒绝注册计划。
func (plan *Plan) MemoryBytes() (int, error) {
	encoded, err := json.Marshal(struct {
		Request Request
		Before  *Page
	}{
		Request: plan.request,
		Before:  plan.before,
	})
	if err != nil {
		return 0, app.Wrap(app.IOError, "Unable to measure the prepared wiki plan.", err)
	}
	return len(encoded)*2 + 4096, nil
}

package compat

import (
	"fmt"
	"net/http"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
)

// Capability 表示受多版本兼容矩阵约束的业务能力标识。
// 所有业务模块统一通过该标识向 compat 查询版本门控，避免在入口层复制版本判断。
type Capability string

// v1.0.0 新增及扩展的能力标识常量，对应各自的版本支持基线。
// 能力名称同时用于 COMPATIBILITY_ERROR 和 VERSION_UNKNOWN 的英文错误提示。
const (
	CapWikiCRUD            Capability = "wiki.crud"
	CapPRDiff              Capability = "pr.diff"
	CapPRReviewLineComment Capability = "pr.review.line_comment"
	CapPRReviewDelete      Capability = "pr.review.delete"
	CapRepoCompare         Capability = "repo.compare"
	CapRepoCodeRead        Capability = "repo.code_read"
	CapCommentManage       Capability = "comment.manage"
)

// versionFloor 描述能力所需的最低语义化版本号（major.minor.patch）。
// 仅作为最低版本门槛检查，不替代 ExactMatch 对已研究版本的校验。
type versionFloor struct {
	major int
	minor int
	patch int
}

// capabilityFloors 集中定义各能力在已研究 Gitea 版本上的最低基线。
// 当前七项能力在 1.22.6 至 28.3.0 的 Swagger 定义中均已存在，基线统一为 1.22.6。
var capabilityFloors = map[Capability]versionFloor{
	CapWikiCRUD:            {major: 1, minor: 22, patch: 6},
	CapPRDiff:              {major: 1, minor: 22, patch: 6},
	CapPRReviewLineComment: {major: 1, minor: 22, patch: 6},
	CapPRReviewDelete:      {major: 1, minor: 22, patch: 6},
	CapRepoCompare:         {major: 1, minor: 22, patch: 6},
	CapRepoCodeRead:        {major: 1, minor: 22, patch: 6},
	CapCommentManage:       {major: 1, minor: 22, patch: 6},
}

// atLeast 按主、次、补丁号顺序比较实例版本是否达到最低基线。
// 调用方须先确认 info.Detected 为 identified，避免未知零值参与比较。
func atLeast(info Info, floor versionFloor) bool {
	if info.Major != floor.major {
		return info.Major > floor.major
	}
	if info.Minor != floor.minor {
		return info.Minor > floor.minor
	}
	return info.Patch >= floor.patch
}

// versionLabel 返回用于错误诊断的实例版本展示文本。
// 原始版本字符串为空时回退为 unknown，避免拼出空版本号。
func versionLabel(info Info) string {
	if info.Raw != "" {
		return info.Raw
	}
	return "unknown"
}

// Require 检查当前检测到的 Gitea 版本是否支持指定能力。
// 未知版本返回 VERSION_UNKNOWN；未定义能力、低于基线或非已验证精确版本返回 COMPATIBILITY_ERROR，不静默降级。
func (info Info) Require(cap Capability) error {
	floor, ok := capabilityFloors[cap]
	if !ok {
		return app.Wrap(
			app.CompatibilityError,
			fmt.Sprintf("Capability %s is not defined in the sotea compatibility matrix.", cap),
			nil,
		)
	}
	if info.Detected != "identified" {
		return app.Wrap(
			app.VersionUnknown,
			fmt.Sprintf("Server version is unknown; cannot verify compatibility for %s. Run sotea instance info to inspect the server.", cap),
			nil,
		)
	}
	if !atLeast(info, floor) {
		return app.Wrap(
			app.CompatibilityError,
			fmt.Sprintf("Gitea %s does not support %s (minimum supported version is %d.%d.%d). Upgrade the Gitea server or use a supported operation.", info.Raw, cap, floor.major, floor.minor, floor.patch),
			nil,
		)
	}
	if !info.ExactMatch {
		return app.Wrap(
			app.CompatibilityError,
			fmt.Sprintf("Gitea %s is not a verified supported version for %s. Run sotea instance info or use a supported Gitea version.", info.Raw, cap),
			nil,
		)
	}
	return nil
}

// ClassifyError 将服务端明确表示方法或接口未实现的 HTTP 405／501 归类为 COMPATIBILITY_ERROR。
// 403、404、401、409 及网络错误等保留原错误类别与 HTTPStatus，不误报为版本不兼容。
func (info Info) ClassifyError(cap Capability, err error) error {
	if err == nil {
		return nil
	}
	failure := app.Failure(err)
	if failure.HTTPStatus == http.StatusMethodNotAllowed || failure.HTTPStatus == http.StatusNotImplemented {
		return &app.Error{
			Code:       app.CompatibilityError,
			Message:    fmt.Sprintf("Gitea %s does not support %s (HTTP %d). Upgrade the Gitea server or use a supported operation.", versionLabel(info), cap, failure.HTTPStatus),
			HTTPStatus: failure.HTTPStatus,
			Cause:      err,
		}
	}
	return err
}

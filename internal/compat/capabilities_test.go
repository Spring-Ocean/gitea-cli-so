package compat

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/gitea"
)

// allCapabilities 返回本次 v1.0.0 纳入版本门控的全部能力常量。
// 集中列出以便各测试统一遍历，防止新增能力遗漏门控回归。
func allCapabilities() []Capability {
	return []Capability{
		CapWikiCRUD,
		CapPRDiff,
		CapPRReviewLineComment,
		CapPRReviewDelete,
		CapRepoCompare,
		CapRepoCodeRead,
		CapCommentManage,
	}
}

// TestCapabilityRequireSupportedVersions 验证七个精确目标版本可通过全部核心能力门控。
// 必须同时覆盖 1.22.6 至 1.27.3 与 28.3.0，确保高低主版本均被放行。
func TestCapabilityRequireSupportedVersions(t *testing.T) {
	versions := []string{"1.22.6", "1.23.8", "1.24.7", "1.25.5", "1.26.4", "1.27.3", "28.3.0"}
	for _, raw := range versions {
		info := Parse(raw)
		for _, cap := range allCapabilities() {
			if err := info.Require(cap); err != nil {
				t.Fatalf("expected %s to support %s, got %v", raw, cap, err)
			}
		}
	}
}

// TestCapabilityRequireUnsupportedAndUnknownVersions 保护低于基线、未验证版本与未知版本的门控契约。
// 低于基线或非精确版本必须返回 COMPATIBILITY_ERROR，未知版本返回 VERSION_UNKNOWN，均不静默放行。
func TestCapabilityRequireUnsupportedAndUnknownVersions(t *testing.T) {
	for _, raw := range []string{"1.21.11", "1.22.5", "0.9.0"} {
		info := Parse(raw)
		for _, cap := range allCapabilities() {
			err := info.Require(cap)
			if err == nil {
				t.Fatalf("expected error for %s and %s", raw, cap)
			}
			failure := app.Failure(err)
			if failure.Code != app.CompatibilityError {
				t.Fatalf("expected %s for %s, got %s", app.CompatibilityError, raw, failure.Code)
			}
			if app.ExitCode(err) != 1 {
				t.Fatalf("expected exit code 1 for %s, got %d", raw, app.ExitCode(err))
			}
			if !strings.Contains(failure.Message, raw) || !strings.Contains(failure.Message, string(cap)) {
				t.Fatalf("expected version %q and capability %q in message %q", raw, cap, failure.Message)
			}
		}
	}

	for _, raw := range []string{"1.27.3-dev", "1.26.5", "28.3.0+custom"} {
		info := Parse(raw)
		err := info.Require(CapWikiCRUD)
		if err == nil {
			t.Fatalf("expected error for unverified version %s", raw)
		}
		failure := app.Failure(err)
		if failure.Code != app.CompatibilityError {
			t.Fatalf("expected %s for %s, got %s", app.CompatibilityError, raw, failure.Code)
		}
		if !strings.Contains(failure.Message, raw) || !strings.Contains(failure.Message, string(CapWikiCRUD)) {
			t.Fatalf("expected version %q and capability %q in message %q", raw, CapWikiCRUD, failure.Message)
		}
	}

	for _, raw := range []string{"", "not-gitea"} {
		info := Parse(raw)
		err := info.Require(CapRepoCodeRead)
		if err == nil {
			t.Fatalf("expected error for unknown version %q", raw)
		}
		failure := app.Failure(err)
		if failure.Code != app.VersionUnknown {
			t.Fatalf("expected %s for %q, got %s", app.VersionUnknown, raw, failure.Code)
		}
		if !strings.Contains(failure.Message, string(CapRepoCodeRead)) {
			t.Fatalf("expected capability %q in message %q", CapRepoCodeRead, failure.Message)
		}
	}

	info := Parse("28.3.0")
	err := info.Require(Capability("unknown.op"))
	if err == nil || app.Failure(err).Code != app.CompatibilityError {
		t.Fatalf("expected %s for undefined capability, got %v", app.CompatibilityError, err)
	}
}

// TestCapabilityClassifyHTTPErrors 验证 HTTP 405／501 映射为不兼容错误而权限与缺失保持原样。
// 必须防止把仓库禁用特性（403）或资源不存在（404）误报为 Gitea 版本不兼容。
func TestCapabilityClassifyHTTPErrors(t *testing.T) {
	info := Parse("1.22.6")
	if err := info.ClassifyError(CapWikiCRUD, nil); err != nil {
		t.Fatalf("expected nil for nil error, got %v", err)
	}

	for _, status := range []int{http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		rawErr := gitea.StatusError(status)
		classified := info.ClassifyError(CapWikiCRUD, rawErr)
		failure := app.Failure(classified)
		if failure.Code != app.CompatibilityError {
			t.Fatalf("expected %s for HTTP %d, got %s", app.CompatibilityError, status, failure.Code)
		}
		if failure.HTTPStatus != status {
			t.Fatalf("expected HTTPStatus %d, got %d", status, failure.HTTPStatus)
		}
		if !errors.Is(classified, rawErr) {
			t.Fatalf("expected wrapped original error in cause chain")
		}
		if !strings.Contains(failure.Message, "1.22.6") || !strings.Contains(failure.Message, string(CapWikiCRUD)) {
			t.Fatalf("expected version and capability in message %q", failure.Message)
		}
	}

	cases := []struct {
		status int
		code   app.Code
	}{
		{http.StatusForbidden, app.PermissionDenied},
		{http.StatusNotFound, app.NotFound},
		{http.StatusUnauthorized, app.AuthRequired},
		{http.StatusConflict, app.Conflict},
		{http.StatusInternalServerError, app.ServerError},
	}
	for _, tc := range cases {
		rawErr := gitea.StatusError(tc.status)
		classified := info.ClassifyError(CapWikiCRUD, rawErr)
		failure := app.Failure(classified)
		if failure.Code != tc.code {
			t.Fatalf("HTTP %d expected code %s, got %s", tc.status, tc.code, failure.Code)
		}
		if failure.HTTPStatus != tc.status {
			t.Fatalf("HTTP %d expected HTTPStatus %d, got %d", tc.status, tc.status, failure.HTTPStatus)
		}
	}
}

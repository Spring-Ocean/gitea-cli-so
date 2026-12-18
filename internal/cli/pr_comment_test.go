package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// TestPRDiffAndCommentCLIValidationAndMenu 保护 PR diff、行审查与评论编辑删除的参数校验和菜单覆盖。
// 非交互缺参或格式错误必须零网络请求返回 INVALID_ARGUMENT，且子命令均接入菜单。
func TestPRDiffAndCommentCLIValidationAndMenu(t *testing.T) {
	cases := [][]string{
		{"pr", "diff", "1", "--format", "invalid"},
		{"pr", "review", "comments", "1"},
		{"pr", "review", "delete", "1", "--yes"},
		{"pr", "comment", "edit", "1", "--yes"},
		{"pr", "comment", "edit", "1", "10", "--yes"},
		{"pr", "comment", "delete", "1", "--yes"},
		{"issue", "comment", "edit", "1", "--yes"},
		{"issue", "comment", "edit", "1", "10", "--yes"},
		{"issue", "comment", "delete", "1", "--yes"},
	}
	for _, args := range cases {
		var out, diagnostic bytes.Buffer
		code := Execute(context.Background(), args, strings.NewReader(""), &out, &diagnostic, "test")
		if code != 2 || !strings.Contains(diagnostic.String(), "INVALID_ARGUMENT") {
			t.Fatalf("args %v expected INVALID_ARGUMENT (code 2), got code=%d diag=%q", args, code, diagnostic.String())
		}
	}

	root := NewRootCommand("test")
	for _, path := range [][]string{{"pr"}, {"pr", "review"}, {"pr", "comment"}, {"issue", "comment"}} {
		cmd, _, err := root.Find(path)
		if err != nil {
			t.Fatalf("Find(%v) failed: %v", path, err)
		}
		if len(menuChoices(cmd)) == 0 {
			t.Fatalf("expected non-empty menu choices for %v", path)
		}
	}
}

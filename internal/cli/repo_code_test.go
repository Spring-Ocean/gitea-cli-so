package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// TestRepoCodeCLIValidationAndMenu 保护 repo 代码只读子命令的参数校验与菜单覆盖。
// 非交互缺参或格式错误必须零网络请求返回 INVALID_ARGUMENT，且四项命令均接入菜单。
func TestRepoCodeCLIValidationAndMenu(t *testing.T) {
	cases := [][]string{
		{"repo", "raw"},
		{"repo", "compare"},
		{"repo", "compare", "main..dev"},
		{"repo", "compare", "main...dev", "--base", "main"},
	}
	for _, args := range cases {
		var out, diagnostic bytes.Buffer
		code := Execute(context.Background(), args, strings.NewReader(""), &out, &diagnostic, "test")
		if code != 2 || !strings.Contains(diagnostic.String(), "INVALID_ARGUMENT") {
			t.Fatalf("args %v expected INVALID_ARGUMENT (code 2), got code=%d diag=%q", args, code, diagnostic.String())
		}
	}

	root := NewRootCommand("test")
	repoCmd, _, err := root.Find([]string{"repo"})
	if err != nil {
		t.Fatal(err)
	}
	choices := menuChoices(repoCmd)
	ids := map[string]bool{}
	for _, choice := range choices {
		ids[choice.ID] = true
	}
	for _, expected := range []string{"repo view", "repo content", "repo raw", "repo tree", "repo compare"} {
		if !ids[expected] {
			t.Fatalf("missing menu choice %q in %+v", expected, choices)
		}
	}
}

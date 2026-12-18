package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWikiCLIValidationAndMenuEntry 保护 Wiki CLI 参数互斥与非交互缺参零写入边界。
// 同时确认主菜单包含 wiki 入口，避免注册命令遗漏持续工作台。
func TestWikiCLIValidationAndMenuEntry(t *testing.T) {
	tempDir := t.TempDir()
	contentFile := filepath.Join(tempDir, "wiki.md")
	if err := os.WriteFile(contentFile, []byte("# Hello"), 0600); err != nil {
		t.Fatal(err)
	}

	var out, diagnostic bytes.Buffer
	code := Execute(
		context.Background(),
		[]string{"wiki", "create", "--title", "Home", "--content", "abc", "--content-file", contentFile, "--yes"},
		strings.NewReader(""),
		&out,
		&diagnostic,
		"test",
	)
	if code != 2 || !strings.Contains(diagnostic.String(), "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT for mutually exclusive content flags, code=%d diag=%q", code, diagnostic.String())
	}

	out.Reset()
	diagnostic.Reset()
	code = Execute(
		context.Background(),
		[]string{"wiki", "create", "--yes"},
		strings.NewReader(""),
		&out,
		&diagnostic,
		"test",
	)
	if code != 2 || !strings.Contains(diagnostic.String(), "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT when title is missing in non-interactive mode, code=%d diag=%q", code, diagnostic.String())
	}

	root := NewRootCommand("test")
	choices := menuChoices(root)
	foundWiki := false
	for _, choice := range choices {
		if choice.ID == "wiki" {
			foundWiki = true
			break
		}
	}
	if !foundWiki {
		t.Fatalf("expected wiki entry in root menu choices: %+v", choices)
	}
}

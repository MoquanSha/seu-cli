package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var docInlineCommandRe = regexp.MustCompile("`seu-cli ([^`]+)`")

func TestDocsCommandSync(t *testing.T) {
	rootDir := filepath.Clean(filepath.Join("..", ".."))
	files := []string{
		filepath.Join(rootDir, "README.md"),
		filepath.Join(rootDir, "skill", "seu-cli", "SKILL.md"),
	}
	root := newRoot()
	checked := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		matches := docInlineCommandRe.FindAllStringSubmatch(string(raw), -1)
		for _, m := range matches {
			snippet := strings.TrimSpace(m[1])
			tokens := strings.Fields(snippet)
			if len(tokens) == 0 {
				continue
			}
			// Skip placeholders like `<命令>` or flags like `--version`
			if strings.HasPrefix(tokens[0], "<") || strings.HasPrefix(tokens[0], "-") {
				continue
			}
			// Extract subcommand path tokens up to first flag, pipe, or placeholder
			var path []string
			for _, tok := range tokens {
				if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "<") || strings.HasPrefix(tok, "[") || strings.Contains(tok, "|") {
					break
				}
				path = append(path, tok)
				if len(path) == 2 {
					break
				}
			}
			if len(path) == 0 {
				continue
			}
			// Try longest matching subcommand path (2 tokens, else 1 token if 2nd token is positional arg)
			found := false
			for n := len(path); n >= 1; n-- {
				cmd, rem, err := root.Find(path[:n])
				if err == nil && cmd != nil && cmd != root && len(rem) == 0 {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s references unknown command `seu-cli %s` (path=%v)", filepath.Base(f), snippet, path)
			}
			checked++
		}
	}
	if checked < 10 {
		t.Fatalf("expected to validate >= 10 doc commands, only checked %d", checked)
	}
}

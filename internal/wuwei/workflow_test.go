package wuwei

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorStrict(t *testing.T) {
	root := t.TempDir()
	writeLibraryFile(t, root, "Start.md", "# Start\n")
	var out bytes.Buffer
	args := []string{"doctor", "--root", root}
	if err := runWorkflow(args, &out); err != nil || !strings.Contains(out.String(), "isolated note") {
		t.Fatalf("default doctor: %v, %s", err, &out)
	}
	out.Reset()
	args = append(args, "--strict")
	if err := runWorkflow(args, &out); !errors.Is(err, CLIFailure(1)) || !strings.Contains(out.String(), "isolated note") {
		t.Fatalf("strict doctor: %v, %s", err, &out)
	}
	writeLibraryFile(t, root, "Index.md", "[start](Start.md)")
	out.Reset()
	if err := runWorkflow(args, &out); err != nil || !strings.Contains(out.String(), "No findings.") {
		t.Fatalf("connected library: %v, %s", err, &out)
	}
}

func TestLintSince(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"team", ".wuwei"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeLibraryFile(t, root, "schema.yaml", "ignore: {paths: ['*.local.md']}\n")
	writeLibraryFile(t, root, "team/schema.yaml", "entities:\n  - entity: task\n    match: {path: '*.md'}\n    required_keys: [owner]\n")
	writeLibraryFile(t, root, "team/Task.md", "# Task\n[[Old]]")
	writeLibraryFile(t, root, "Index.md", "[task](team/Task.md)")
	writeLibraryFile(t, root, "private.local.md", "[[Missing]]")
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "."},
		{"-c", "user.name=Wuwei", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false", "commit", "-qm", "initial"},
	} {
		c := exec.Command("git", args...)
		c.Dir = root
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	for _, tt := range []struct {
		name, path, content, want string
	}{
		{"原有问题行号变化", "team/Task.md", "# Task\n\n[[Old]]", ""},
		{"同一断链新增一次", "team/Task.md", "# Task\n[[Old]]\n[[Old]]", "team/Task.md:3"},
		{"未修改的引用方", "team/Task.md", "", "Index.md:1"},
		{"新增文件", "New.md", "![[Gone.md]]", "New.md:1"},
		{"无效共享视图", ".wuwei/views.yaml", "views: [{name: bad, entity: missing}]", ".wuwei/views.yaml"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.content == "" {
				if err := os.Remove(filepath.Join(root, tt.path)); err != nil {
					t.Fatal(err)
				}
			} else {
				writeLibraryFile(t, root, tt.path, tt.content)
			}
			var out bytes.Buffer
			err := runWorkflow([]string{"lint", "--root", root, "--views", "--since", "HEAD"}, &out)
			if tt.want == "" {
				if err != nil || out.String() != "No findings.\n" {
					t.Fatal(err, out.String())
				}
			} else if err == nil || !strings.Contains(out.String()+err.Error(), tt.want) {
				t.Fatal(err, out.String())
			}
			if err != nil && errors.Is(err, CLIFailure(1)) && strings.Contains(out.String(), "requires") {
				t.Fatal("重复报告已有的局部规则问题", out.String())
			}
		})
	}
	if err := runWorkflow([]string{"lint", "--root", root, "--since", "unknown-ref"}, &bytes.Buffer{}); err == nil {
		t.Fatal("无效提交必须报错")
	}
}

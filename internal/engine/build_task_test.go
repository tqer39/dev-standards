package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// The go build task writes into bin/, so it must not overwrite a file the
// repository tracks there (such as a launcher script with a command's name).
func TestGoBuildTaskKeepsTrackedFilesInBin(t *testing.T) {
	tree := fixture(t)
	adopt(t, tree)
	var tasks map[string]map[string]any
	if _, err := toml.Decode(read(t, tree.Root, ".standards/tasks.standards.toml"), &tasks); err != nil {
		t.Fatal(err)
	}
	script, _ := tasks["build"]["run"].(string)
	run := func() (string, error) {
		cmd := exec.Command("sh", "-c", script)
		cmd.Dir = tree.Root
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", tree.Root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
	}

	write(t, tree.Root, "bin/project", "#!/bin/sh\necho launcher\n")
	git("add", ".")
	git("add", "-f", "bin/project")
	git("commit", "--quiet", "-m", "launcher")
	out, err := run()
	if err == nil || !strings.Contains(out, "bin/ に追跡中のファイルがある") {
		t.Fatalf("build over a tracked bin/ file: %v %s", err, out)
	}
	if got := read(t, tree.Root, "bin/project"); got != "#!/bin/sh\necho launcher\n" {
		t.Fatalf("tracked bin/project was changed: %q", got)
	}

	git("rm", "--quiet", "bin/project")
	git("commit", "--quiet", "-m", "remove launcher")
	if out, err := run(); err != nil {
		t.Fatalf("build without tracked bin/ files: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(tree.Root, "bin", "project")); err != nil {
		t.Fatal(err)
	}
}

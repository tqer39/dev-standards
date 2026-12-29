package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// cloneWithUmask は、指定した umask の環境で利用先を clone する。
func cloneWithUmask(t *testing.T, source, umask string) *Tree {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "clone")
	cmd := exec.Command("sh", "-c", `umask "$1" && git clone --quiet "$2" "$3"`, "sh", umask, source, dir)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	tree, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tree.Close() })
	return tree
}

func assertPerm(t *testing.T, tree *Tree, name string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(filepath.Join(tree.Root, name))
	if err != nil || info.Mode().Perm() != want {
		t.Fatalf("%s: want %o: %v %v", name, want, info, err)
	}
}

// 内容が同じ clone は、umask が 022 でも 077 でも check を通り、state の内容も変わらない。
func TestCheckAcceptsClonesMadeUnderAnyUmask(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses portable mode normalization")
	}
	source := fixture(t)
	adopt(t, source)
	commit(t, source.Root)
	for umask, perm := range map[string]os.FileMode{"022": 0644, "077": 0600} {
		t.Run(umask, func(t *testing.T) {
			tree := cloneWithUmask(t, source.Root, umask)
			assertPerm(t, tree, "mise.toml", perm)
			if _, err := tree.Check(); err != nil {
				t.Fatal(err)
			}
			p, err := tree.Plan(Request{Mode: "reapply"})
			if err != nil || len(p.Changes) != 0 || len(p.Conflicts) != 0 {
				t.Fatalf("clone is not idempotent: %+v %v", p, err)
			}
		})
	}
}

// umask 077 の clone で再適用しても、手元の権限を広げず、ほかの clone で通る state を残す。
func TestReapplyInRestrictiveCloneKeepsModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses portable mode normalization")
	}
	source := fixture(t)
	adopt(t, source)
	commit(t, source.Root)
	tree := cloneWithUmask(t, source.Root, "077")
	local := filepath.Join(tree.Root, ".standards/gitignore.local")
	if err := os.WriteFile(local, []byte("custom/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := tree.Plan(Request{Mode: "reapply"})
	if err != nil || len(p.Changes) == 0 || len(p.Conflicts) != 0 {
		t.Fatalf("unexpected plan: %+v %v", p, err)
	}
	if err := tree.Apply(p); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".gitignore", ".standards/state.json"} {
		assertPerm(t, tree, name, 0600)
	}
	commit(t, tree.Root)
	if _, err := cloneWithUmask(t, tree.Root, "022").Check(); err != nil {
		t.Fatalf("state written in a restrictive clone is rejected elsewhere: %v", err)
	}
}

// umask で説明できない違いは、これまでどおり変更として検出する。
func TestCheckStillRejectsOtherModeChanges(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses portable mode normalization")
	}
	source := fixture(t)
	adopt(t, source)
	commit(t, source.Root)
	for name, mode := range map[string]os.FileMode{
		"executable": 0755, "owner executable only": 0700, "group writable": 0664, "world writable": 0666, "owner read only": 0444,
	} {
		t.Run(name, func(t *testing.T) {
			tree := cloneWithUmask(t, source.Root, "022")
			if err := os.Chmod(filepath.Join(tree.Root, "mise.toml"), mode); err != nil {
				t.Fatal(err)
			}
			if _, err := tree.Check(); ExitCode(err) != 1 {
				t.Fatalf("mode %o accepted: %v", mode, err)
			}
		})
	}
	t.Run("content", func(t *testing.T) {
		tree := cloneWithUmask(t, source.Root, "077")
		path := filepath.Join(tree.Root, "mise.toml")
		if err := os.WriteFile(path, []byte(read(t, tree.Root, "mise.toml")+"# edited\n"), 0600); err != nil {
			t.Fatal(err)
		}
		p, err := tree.Plan(Request{Mode: "reapply"})
		if err != nil || len(p.Conflicts) != 1 || !strings.Contains(p.Conflicts[0], "mise.toml") {
			t.Fatalf("edited content accepted: %+v %v", p, err)
		}
	})
}

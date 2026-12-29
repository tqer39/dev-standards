package engine

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func skipSelfPath(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows では PATH を変えない")
	}
}

// privateTemp は、一時フォルダの置き場所をこのテスト専用にする。
func privateTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

func assertEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("一時フォルダが残っている: %v %v", entries, err)
	}
}

func TestSelfPathIsPrivateAndRemoved(t *testing.T) {
	skipSelfPath(t)
	tree := fixture(t)
	temp := privateTemp(t)
	dir, cleanup := tree.selfPath()
	if dir == "" {
		t.Fatal("一時フォルダを作れない")
	}
	info, err := os.Lstat(dir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("ほかのユーザーから触れる: %v %v", info, err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(dir, "dev-standards")); err != nil || target != self {
		t.Fatalf("自分自身を指していない: %s %v", target, err)
	}
	cleanup()
	assertEmpty(t, temp)
}

// 差し替えられる場所、リポジトリの中、使えない場所では、PATH を変えずに続ける。
func TestSelfPathFallsBack(t *testing.T) {
	skipSelfPath(t)
	tree := fixture(t)
	open := t.TempDir()
	if err := os.Chmod(open, 0777); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(open, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	separator := filepath.Join(t.TempDir(), "a:b")
	if err := os.Mkdir(separator, 0700); err != nil {
		t.Fatal(err)
	}
	for name, temp := range map[string]string{
		"writable": open, "writable ancestor": nested, "repository": tree.Root, "separator": separator, "missing": filepath.Join(open, "missing"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TMPDIR", temp)
			dir, cleanup := tree.selfPath()
			defer cleanup()
			if dir != "" {
				t.Fatalf("使ってはいけない場所を使った: %s", dir)
			}
			cmd := exec.Command("true")
			if withPath(cmd, dir); cmd.Env != nil {
				t.Fatal("環境を変えた")
			}
		})
	}
	if err := os.Chmod(open, 0777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", open)
	dir, cleanup := tree.selfPath()
	defer cleanup()
	if dir == "" {
		t.Fatal("sticky の付いた共有の一時フォルダを使えない")
	}
}

// 第三者が所有するフォルダは、sticky が付いていても、祖先にあっても使わない。
func TestReplaceProtectedRequiresTrustedOwners(t *testing.T) {
	skipSelfPath(t)
	ancestor, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(ancestor, "parent")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if !replaceProtected(parent, fileOwner) {
		t.Fatal("自分と root だけが所有する場所を拒否した")
	}
	for name, foreign := range map[string]string{"parent": parent, "ancestor": ancestor} {
		target, err := os.Lstat(foreign)
		if err != nil {
			t.Fatal(err)
		}
		// 他人の所有にするには root が要るので、所有者の読み取りだけを差し替える。
		for reason, known := range map[string]bool{"other user": true, "unknown": false} {
			owner := func(info os.FileInfo) (int, bool) {
				if os.SameFile(info, target) {
					return os.Geteuid() + 1, known
				}
				return fileOwner(info)
			}
			if replaceProtected(parent, owner) {
				t.Fatalf("%s の所有者が %s なのに認めた", name, reason)
			}
		}
	}
}

// Verify の子は実行中の CLI を PATH の先頭で見つけ、成功でも失敗でも一時フォルダを残さない。
func TestVerifyPutsItselfOnThePath(t *testing.T) {
	skipSelfPath(t)
	tree := fixture(t)
	adopt(t, tree)
	commit(t, tree.Root)
	bin := t.TempDir()
	// 版の決まらない shim の代わり。先に見つかると、タスクが失敗する。
	for name, script := range map[string]string{
		"dev-standards": "#!/bin/sh\nexit 1\n",
		"mise":          "#!/bin/sh\nreadlink \"$(command -v dev-standards)\" || exit 1\n[ \"$2\" != \"$FAIL_TASK\" ]\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, failing := range []string{"", "format:check"} {
		t.Run("fail="+failing, func(t *testing.T) {
			temp := privateTemp(t)
			t.Setenv("FAIL_TASK", failing)
			var log strings.Builder
			if _, err := tree.Verify(&log); (err != nil) != (failing != "") {
				t.Fatalf("%v\n%s", err, log.String())
			}
			if !strings.HasPrefix(log.String(), self+"\n") {
				t.Fatalf("実行中の CLI を使っていない: %s", log.String())
			}
			assertEmpty(t, temp)
		})
	}
}

// TestSelfPathHelper は、中断を確かめるテストが子プロセスとして動かす。
func TestSelfPathHelper(t *testing.T) {
	root := os.Getenv("DEV_STANDARDS_SELF_PATH_HELPER")
	if root == "" {
		t.Skip("子プロセス専用")
	}
	dir, cleanup := (&Tree{Root: root}).selfPath()
	defer cleanup()
	fmt.Println("ready " + dir)
	time.Sleep(time.Minute)
}

func TestSelfPathIsRemovedOnSignal(t *testing.T) {
	skipSelfPath(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := func(t *testing.T, prelude string) (*exec.Cmd, *bufio.Reader, string) {
		t.Helper()
		temp := privateTemp(t)
		cmd := exec.Command("sh", "-c", prelude+`exec "$0" -test.run='^TestSelfPathHelper$'`, self)
		cmd.Env = append(os.Environ(), "DEV_STANDARDS_SELF_PATH_HELPER="+t.TempDir())
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		reader := bufio.NewReader(out)
		line, err := reader.ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "ready "+temp[:1]) {
			t.Fatalf("子プロセスが始まらない: %q %v", line, err)
		}
		return cmd, reader, temp
	}
	finish := func(t *testing.T, cmd *exec.Cmd, reader io.Reader, temp string, want syscall.Signal) {
		t.Helper()
		_, _ = io.Copy(io.Discard, reader)
		_ = cmd.Wait()
		// 中断として終わったことが、呼び出し元にも伝わる。
		if got := cmd.ProcessState.String(); got != "signal: "+want.String() {
			t.Fatalf("別の終わり方をした: %s", got)
		}
		assertEmpty(t, temp)
	}
	for _, s := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(s.String(), func(t *testing.T) {
			cmd, reader, temp := start(t, "")
			if err := cmd.Process.Signal(s); err != nil {
				t.Fatal(err)
			}
			finish(t, cmd, reader, temp, s)
		})
	}
	t.Run("nohup", func(t *testing.T) {
		cmd, reader, temp := start(t, "trap '' HUP; ")
		if err := cmd.Process.Signal(syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
		if entries, err := os.ReadDir(temp); err != nil || len(entries) != 1 {
			t.Fatalf("無視するはずの SIGHUP で片付けた: %v %v", entries, err)
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		finish(t, cmd, reader, temp, syscall.SIGTERM)
	})
}

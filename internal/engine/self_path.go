package engine

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

const selfPathPrefix = "dev-standards-path-"

// selfPath は、実行中の CLI への symlink だけを置いた一時フォルダを作る。
// 子の mise は自分が管理する installs のパスを PATH から外すので、CLI を mise.toml に固定していない利用先では、
// go プロファイルの format:check などが版の決まらない shim を呼んで失敗する。mise の管理外のフォルダなら残る。
// 作れない環境と、ほかのユーザーが中身を差し替えられる場所では空を返し、PATH を変えない。
func (t *Tree) selfPath() (string, func()) {
	none := func() {}
	if runtime.GOOS == "windows" {
		return "", none
	}
	self, err := os.Executable()
	if err != nil {
		return "", none
	}
	parent, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", none
	}
	if parent, err = filepath.EvalSymlinks(parent); err != nil {
		return "", none
	}
	// リポジトリの中に作ると、検証記録の指紋に入る。
	if parent == t.Root || strings.HasPrefix(parent, t.Root+string(filepath.Separator)) ||
		strings.ContainsRune(parent, filepath.ListSeparator) || !replaceProtected(parent, fileOwner) {
		return "", none
	}
	dir, err := os.MkdirTemp(parent, selfPathPrefix)
	if err != nil {
		return "", none
	}
	remove := func() { _ = os.RemoveAll(dir) }
	if info, err := os.Lstat(dir); err != nil || info.Mode().Perm()&0077 != 0 {
		remove()
		return "", none
	}
	if err := os.Symlink(self, filepath.Join(dir, "dev-standards")); err != nil {
		remove()
		return "", none
	}
	return dir, removeOnSignal(remove)
}

// replaceProtected は、dir の下に作ったフォルダをほかのユーザーが改名や削除で差し替えられないことを確かめる。
// ほかのユーザーが書けるフォルダは、/tmp のように sticky が付いたものだけを認める。
// フォルダの所有者は sticky でも中身を改名でき、権限も変えられるので、所有者は自分か root に限る。
func replaceProtected(dir string, owner func(os.FileInfo) (int, bool)) bool {
	for {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 && info.Mode()&os.ModeSticky == 0 {
			return false
		}
		if uid, ok := owner(info); !ok || uid != 0 && uid != os.Geteuid() {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return true
		}
		dir = parent
	}
}

// removeOnSignal は、中断されたときも remove を行ってから、同じシグナルで終わる。
// 無視する設定で起動されたシグナル（nohup など）には触れない。
func removeOnSignal(remove func()) func() {
	var watched []os.Signal
	for _, s := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !signal.Ignored(s) {
			watched = append(watched, s)
		}
	}
	if len(watched) == 0 {
		return remove
	}
	received := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(received, watched...)
	go func() {
		select {
		case s := <-received:
			remove()
			signal.Reset(s)
			if p, err := os.FindProcess(os.Getpid()); err == nil {
				_ = p.Signal(s)
			}
		case <-done:
		}
	}()
	return func() {
		signal.Stop(received)
		close(done)
		remove()
	}
}

func withPath(cmd *exec.Cmd, dir string) {
	if dir != "" {
		cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
}

package automation

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bundle "github.com/tqer39/dev-standards"
)

func TestLockedRuntimeInstallPreservesSourcesAndSupportsNewerLauncher(t *testing.T) {
	old, newer := buildRuntime(t, "0.0.1"), buildRuntime(t, "0.0.2")
	id := runtimeIdentity{"0.0.1", bundle.Digest()}
	repo := launcherReviewRepository(t, id)
	put(t, repo, ".standards/repository.yml", "manual: true\n")
	put(t, repo, ".editorconfig", "手編集した管理ファイル\n")
	originals := map[string]string{}
	for _, name := range []string{".editorconfig", ".standards/repository.yml", ".standards/lock.json"} {
		data, err := os.ReadFile(filepath.Join(repo, name))
		if err != nil {
			t.Fatal(err)
		}
		originals[name] = string(data)
	}
	before := runGit(t, repo, "status", "--porcelain=v1")
	if out, err := runtimeCommand(t, old, repo, "", "install-runtime"); err != nil {
		t.Fatalf("初回配置: %v %s", err, out)
	}
	cache := filepath.Join(repo, ".standards/cache", executableName())
	if actual, err := inspectRuntime(context.Background(), Exec{}, cache); err != nil || actual != id {
		t.Fatalf("採用版を配置しない: %+v %v", actual, err)
	}
	first, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := runtimeCommand(t, old, repo, "", "install-runtime"); err != nil {
		t.Fatalf("再配置: %v %s", err, out)
	}
	if out, err := runtimeCommand(t, newer, repo, "", "install-runtime"); err == nil || !strings.Contains(out, "一致しません") {
		t.Fatalf("別の版を配置した: %v %s", err, out)
	}
	after, err := os.ReadFile(cache)
	if err != nil || string(first) != string(after) {
		t.Fatal("拒否した CLI でキャッシュを変更した")
	}
	if got := runGit(t, repo, "status", "--porcelain=v1"); got != before {
		t.Fatalf("設定を変更した: %s -> %s", before, got)
	}
	if out, err := runtimeCommand(t, newer, repo, "", "runtime-check"); err == nil {
		t.Fatalf("共有実行環境なしで別の版を許した: %s", out)
	}
	state := t.TempDir()
	if _, err := publishRuntime(context.Background(), Exec{}, old, state, id); err != nil {
		t.Fatal(err)
	}
	if err := InstallRuntime(repo, newer, state); err != nil {
		t.Fatal(err)
	}
	if out, err := runtimeCommand(t, cache, repo, "", "runtime-check"); err != nil {
		t.Fatalf("新しい起動口から採用版を選べない: %v %s", err, out)
	}
	if got := runGit(t, repo, "status", "--porcelain=v1"); got != before {
		t.Fatal("実行環境の照合が設定を変更した")
	}
	for name, original := range originals {
		data, err := os.ReadFile(filepath.Join(repo, name))
		if err != nil || string(data) != original {
			t.Fatalf("%s の内容を変更した: %v", name, err)
		}
	}
}

package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bundle "github.com/tqer39/dev-standards"
)

func TestUpgradeCLIPinChangesOnlyThePinnedVersion(t *testing.T) {
	const key = `"go:github.com/tqer39/dev-standards/cmd/dev-standards"`
	for name, content := range map[string]string{
		"コメントと他のツール": "# 版を揃える\n[tools]\nnode = \"26.15.1\" # 0.4.1\n" + key + " = \"0.4.1\" # CLI 0.4.1\nlefthook = \"0.4.1\"\n",
		"v 付き":       "[tools]\n" + key + " = \"v0.4.1\"\n",
		"単一引用符":      "[tools]\n'go:github.com/tqer39/dev-standards/cmd/dev-standards'='0.4.1'\n",
		"CRLF":       "[tools]\r\n" + key + " = \"0.4.1\"\r\n",
		"インライン表":     "tools = { node = \"26.15.1\", " + key + " = \"0.4.1\" }\n",
		"コメントの同じ記述":  "# " + key + " = \"0.4.1\"\n[tools]\n" + key + " = \"0.4.1\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			got, err := upgradeCLIPin(content)
			if err != nil {
				t.Fatal(err)
			}
			// 最後の CLI の固定版だけが変わる。
			at := strings.LastIndex(content, "dev-standards/cmd/dev-standards")
			want := content[:at] + strings.Replace(content[at:], "0.4.1", bundle.Version, 1)
			if got != want {
				t.Fatalf("got %q want %q", got, want)
			}
			if again, err := upgradeCLIPin(got); err != nil || again != got {
				t.Fatalf("再実行で変化した: %q %v", again, err)
			}
		})
	}
	for name, content := range map[string]string{
		"固定なし":   "[tools]\nnode = \"26.15.1\"\n",
		"空":      "",
		"別の表":    "[env]\n" + key + " = \"0.4.1\"\n",
		"latest": "[tools]\n" + key + " = \"latest\"\n",
		"同じ版":    "[tools]\n" + key + " = \"" + bundle.Version + "\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := upgradeCLIPin(content); err != nil || got != content {
				t.Fatalf("変えないはずの正本を変えた: %q %v", got, err)
			}
		})
	}
	for name, content := range map[string]string{
		"新しい固定版":   "[tools]\n" + key + " = \"99.0.0\"\n",
		"書き換えられない": "[tools]\n\"go:github.com/tqer39/dev-standards/cmd/dev\\u002dstandards\" = \"0.4.1\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := upgradeCLIPin(content); err == nil {
				t.Fatalf("拒否しなかった: %q", got)
			}
		})
	}
}

// 正本の固定版を書き換えた後に失敗しても、元の内容とファイルモードに戻る。
func TestUpgradeRestoresPinnedCLIAfterFailure(t *testing.T) {
	const source = ".standards/mise.project.toml"
	tree, req := projectFixture(t)
	write(t, tree.Root, "mise.toml", strings.Replace(read(t, tree.Root, "mise.toml"), "[tools]\n", "[tools]\n\"go:github.com/tqer39/dev-standards/cmd/dev-standards\" = \"0.4.1\"\n", 1))
	plan, err := tree.Plan(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Apply(plan); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(tree.Root, source)
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	before := read(t, tree.Root, source)
	plan, err = tree.Plan(Request{Mode: "upgrade"})
	if err != nil {
		t.Fatal(err)
	}
	next := 0
	for i, c := range plan.Changes {
		if c.Path == source {
			next = i + 1
		}
	}
	if next == 0 || next == len(plan.Changes) {
		t.Fatalf("正本の後に書き込みがない: %+v", plan.Changes)
	}
	injected := errors.New("write failure")
	if err := tree.apply(plan, func(i int) error {
		if i != next {
			return nil
		}
		if read(t, tree.Root, source) == before {
			t.Fatal("失敗の前に正本が更新されていない")
		}
		return injected
	}); !errors.Is(err, injected) {
		t.Fatalf("rollback: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, tree.Root, source) != before || info.Mode().Perm() != 0600 {
		t.Fatalf("正本が元に戻らない: %v", info.Mode())
	}
}

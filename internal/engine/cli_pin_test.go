package engine

import (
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

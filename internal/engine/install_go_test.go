package engine

import (
	"strings"
	"testing"

	bundle "github.com/tqer39/dev-standards"
)

func TestInstallGoCheckAfterUpgrade(t *testing.T) {
	for _, location := range []string{".standards/mise.project.toml", ".standards/tasks.project.toml"} {
		for _, tc := range []struct {
			name, tools string
			fail        bool
		}{
			{"古い版", `tools = { go = "1.27.3" }`, true},
			{"古いマイナー版", `tools = { go = "1.26.99" }`, true},
			{"要求版", `tools = { go = "1.27.5" }`, false},
			{"新しい版", `tools = { go = "1.27.10" }`, false},
			{"固定しない版", `tools = { go = "latest" }`, true},
			{"配列", `tools = { go = ["1.27.5"] }`, true},
			{"上書きなし", `tools = { node = "26.13.1" }`, false},
		} {
			t.Run(location+"/"+tc.name, func(t *testing.T) {
				tree, req := projectFixture(t)
				header := `[tasks."standards:install"]`
				if location == ".standards/tasks.project.toml" {
					header = `["standards:install"]`
				}
				local := header + "\n" + tc.tools + "\nrun = 'echo existing'\n"
				if location == ".standards/mise.project.toml" {
					write(t, tree.Root, "mise.toml", read(t, tree.Root, "mise.toml")+local)
				} else {
					write(t, tree.Root, location, local)
				}
				req.Automation = true
				plan, err := tree.Plan(req)
				if err != nil {
					t.Fatal(err)
				}
				if err := tree.Apply(plan); err != nil {
					t.Fatal(err)
				}
				source := read(t, tree.Root, location)
				// 旧採用版からの更新でも固有タスクは管理対象へ取り込まない。
				var manifest Manifest
				if err := bundle.Decode([]byte(read(t, tree.Root, ".standards/repository.yml")), "repository", &manifest); err != nil {
					t.Fatal(err)
				}
				manifest.Standard.Version = "0.4.49"
				write(t, tree.Root, ".standards/repository.yml", string(JSON(manifest)))
				var lock Lock
				if err := strictJSON(read(t, tree.Root, ".standards/lock.json"), &lock); err != nil {
					t.Fatal(err)
				}
				lock.Version = "0.4.49"
				write(t, tree.Root, ".standards/lock.json", string(JSON(lock)))
				commit(t, tree.Root)
				plan, err = tree.Plan(Request{Mode: "upgrade"})
				if err != nil {
					t.Fatal(err)
				}
				if err := tree.Apply(plan); err != nil {
					t.Fatal(err)
				}
				if read(t, tree.Root, location) != source {
					t.Fatal("更新が固有タスクを書き換えた")
				}
				report, err := tree.Check()
				if tc.fail && ExitCode(err) != 1 {
					t.Fatalf("不一致を終了コード 1 にしない: %v", err)
				}
				if !tc.fail && err != nil {
					t.Fatal(err)
				}
				found := false
				for _, result := range report.Results {
					if result.Check == "install-go" {
						found = true
						if (result.Status == "fail") != tc.fail {
							t.Fatalf("誤った判定: %+v", result)
						}
						if tc.fail && (!strings.Contains(result.Evidence, location) || !strings.Contains(result.Evidence, "1.27.5") || !strings.Contains(result.Evidence, "apply")) {
							t.Fatalf("修正手順がない: %+v", result)
						}
					}
				}
				if !found {
					t.Fatal("install-go の検査結果がない")
				}
				if tc.fail {
					fixed := strings.Replace(source, tc.tools, `tools = { go = "1.27.5" }`, 1)
					write(t, tree.Root, location, fixed)
					plan, err = tree.Plan(Request{Mode: "reapply"})
					if err != nil {
						t.Fatal(err)
					}
					if err := tree.Apply(plan); err != nil {
						t.Fatal(err)
					}
					if _, err := tree.Check(); err != nil {
						t.Fatalf("正本の修正と再生成で解消しない: %v", err)
					}
				}
				again, err := tree.Plan(Request{Mode: "reapply"})
				if err != nil || len(again.Changes) != 0 {
					t.Fatalf("再適用: %+v %v", again, err)
				}
			})
		}
	}
}

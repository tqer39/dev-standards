package engine

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	bundle "github.com/tqer39/dev-standards"
)

func TestPlatformDefaultsApplyReplayConflictAndFailure(t *testing.T) {
	for _, automation := range []bool{false, true} {
		t.Run(map[bool]string{false: "adopt", true: "onboard"}[automation], func(t *testing.T) {
			tree := fixture(t)
			plan, err := tree.Plan(Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: automation})
			if err != nil {
				t.Fatal(err)
			}
			injected := errors.New("書き込み失敗")
			if err := tree.apply(plan, func(i int) error {
				if i > 0 && plan.Changes[i-1].Path == ".standards/repository.yml" {
					return injected
				}
				return nil
			}); !errors.Is(err, injected) {
				t.Fatal(err)
			}
			snapshot, err := tree.Read(".standards/repository.yml")
			if err != nil || snapshot.Exists {
				t.Fatalf("失敗した適用が宣言を残した: %+v %v", snapshot, err)
			}
			if err := tree.Apply(plan); err != nil {
				t.Fatal(err)
			}
			original := read(t, tree.Root, ".standards/repository.yml")
			var m Manifest
			if err := bundle.Decode([]byte(original), "repository", &m); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(m.Platforms, []string{"macos", "linux"}) {
				t.Fatalf("新規の既定: %v", m.Platforms)
			}
			again, err := tree.Plan(Request{Mode: "reapply"})
			if err != nil || len(again.Changes) != 0 || len(again.Conflicts) != 0 {
				t.Fatalf("再適用: %+v %v", again, err)
			}
			if _, err := tree.Check(); err != nil {
				t.Fatal(err)
			}
			write(t, tree.Root, "mise.toml", read(t, tree.Root, "mise.toml")+"# 利用先の変更\n")
			conflict, err := tree.Plan(Request{Mode: "reapply"})
			if err != nil || len(conflict.Conflicts) == 0 || tree.Apply(conflict) == nil {
				t.Fatalf("衝突: %+v %v", conflict, err)
			}
			if read(t, tree.Root, ".standards/repository.yml") != original {
				t.Fatal("衝突時に宣言を変更した")
			}
		})
	}
}

func TestUpgradePreservesDeclaredWindowsAndRequiredChecks(t *testing.T) {
	tree := adoptWithAutomation(t)
	const manifestPath = ".standards/repository.yml"
	var m Manifest
	if err := bundle.Decode([]byte(read(t, tree.Root, manifestPath)), "repository", &m); err != nil {
		t.Fatal(err)
	}
	m.Platforms = []string{"windows", "macos", "linux"}
	write(t, tree.Root, manifestPath, string(JSON(m)))
	before := read(t, tree.Root, manifestPath)
	workflow := read(t, tree.Root, ".github/workflows/dev-standards.yml")
	if _, err := tree.Check(); err != nil {
		t.Fatal(err)
	}
	// 版だけを戻した入力で、更新処理が利用先の OS 宣言を保持することを確かめる。
	m.Standard.Version = "0.4.44"
	write(t, tree.Root, manifestPath, string(JSON(m)))
	var lock Lock
	if err := strictJSON(read(t, tree.Root, ".standards/lock.json"), &lock); err != nil {
		t.Fatal(err)
	}
	lock.Version = "0.4.44"
	write(t, tree.Root, ".standards/lock.json", string(JSON(lock)))
	plan, err := tree.Plan(Request{Mode: "upgrade", Automation: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Apply(plan); err != nil {
		t.Fatal(err)
	}
	if read(t, tree.Root, manifestPath) != before {
		t.Fatal("更新で既存の宣言を変更した")
	}
	if read(t, tree.Root, ".github/workflows/dev-standards.yml") != workflow {
		t.Fatal("必須チェックの構成を変更した")
	}
	if _, err := tree.Check(); err != nil {
		t.Fatal(err)
	}
	again, err := tree.Plan(Request{Mode: "reapply"})
	if err != nil || len(again.Changes) != 0 || len(again.Conflicts) != 0 {
		t.Fatalf("更新後の再適用: %+v %v", again, err)
	}
	for _, profile := range []string{"go", "node-npm", "python-uv", "mise-project"} {
		m.Components[0].Profile = profile
		legacy := componentWorkflow(m, "")
		m.Platforms = []string{"macos", "linux"}
		if componentWorkflow(m, "") != legacy || strings.Contains(legacy, "windows-latest") {
			t.Fatalf("%s の platforms が必須チェックを変えた", profile)
		}
		m.Platforms = []string{"windows", "macos", "linux"}
	}
}

package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	bundle "github.com/tqer39/dev-standards"
)

func setRelease(t *testing.T, root string, release any) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(read(t, root, ".standards/repository.yml")), &m); err != nil {
		t.Fatal(err)
	}
	if release == nil {
		delete(m, "release")
	} else {
		m["release"] = release
	}
	write(t, root, ".standards/repository.yml", string(JSON(m)))
}

func reapply(t *testing.T, tree *Tree) *Plan {
	t.Helper()
	plan, err := tree.Plan(Request{Mode: "reapply"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Conflicts) != 0 {
		t.Fatalf("conflicts: %v", plan.Conflicts)
	}
	if err := tree.Apply(plan); err != nil {
		t.Fatal(err)
	}
	commit(t, tree.Root)
	again, err := tree.Plan(Request{Mode: "reapply"})
	if err != nil || len(again.Changes) != 0 || len(again.Conflicts) != 0 {
		t.Fatalf("not idempotent: %+v %v", again, err)
	}
	return plan
}

// The release option delivers the same scripts dev-standards uses itself and
// a release task whose environment carries each repository-specific value.
func TestReleaseFlowIsGeneratedAndReleased(t *testing.T) {
	for _, automation := range []bool{false, true} {
		t.Run(map[bool]string{false: "adopt", true: "automation"}[automation], func(t *testing.T) {
			tree := fixture(t)
			plan, err := tree.Plan(Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: automation})
			if err != nil {
				t.Fatal(err)
			}
			if err := tree.Apply(plan); err != nil {
				t.Fatal(err)
			}
			commit(t, tree.Root)
			before := read(t, tree.Root, ".standards/tasks.standards.toml")
			publish := `bash .standards/release/release-dispatch.sh "$1" "$3" release.yml -f version="$1"`
			version := `git show "$1:pyproject.toml" | sed -n 's/^version = "\(.*\)"$/\1/p' | head -n 1`
			setRelease(t, tree.Root, map[string]any{"ciWorkflow": "ci.yml", "ciJob": "workflow-result", "versionCommand": version, "publishCommand": publish})
			reapply(t, tree)

			for _, name := range releasePaths {
				if read(t, tree.Root, name) != bundle.Read("templates/release/"+filepath.Base(name)) {
					t.Fatalf("%s differs from the bundle", name)
				}
			}
			tasks := read(t, tree.Root, ".standards/tasks.standards.toml")
			if !strings.HasPrefix(tasks, before) {
				t.Fatal("release changed the other tasks")
			}
			var parsed map[string]struct {
				Env map[string]string `toml:"env"`
				Run string            `toml:"run"`
			}
			if _, err := toml.Decode(tasks, &parsed); err != nil {
				t.Fatal(err)
			}
			env := parsed["release"].Env
			want := map[string]string{"RELEASE_CI_WORKFLOW": "ci.yml", "RELEASE_CI_JOB": "workflow-result", "RELEASE_VERSION_CMD": version, "RELEASE_PUBLISH_CMD": publish, "RELEASE_VERIFY_CMD": ""}
			if len(env) != len(want) {
				t.Fatalf("env: %v", env)
			}
			for k, v := range want {
				if env[k] != v {
					t.Fatalf("%s = %q, want %q", k, env[k], v)
				}
			}
			if !strings.Contains(parsed["release"].Run, "bash .standards/release/release.sh") {
				t.Fatalf("run: %q", parsed["release"].Run)
			}
			var state State
			if err := strictJSON(read(t, tree.Root, ".standards/state.json"), &state); err != nil {
				t.Fatal(err)
			}
			for _, name := range releasePaths {
				if _, ok := state.Files[name]; !ok {
					t.Fatalf("%s is not owned", name)
				}
			}
			if automation {
				workflow := read(t, tree.Root, ".github/workflows/dev-standards.yml")
				if !strings.Contains(workflow, "'"+releasePaths[0]+"'") {
					t.Fatal("CI does not expect the release scripts")
				}
			}

			setRelease(t, tree.Root, nil)
			reapply(t, tree)
			for _, name := range releasePaths {
				if _, err := os.Stat(filepath.Join(tree.Root, name)); !os.IsNotExist(err) {
					t.Fatalf("%s remains: %v", name, err)
				}
			}
			if read(t, tree.Root, ".standards/tasks.standards.toml") != before {
				t.Fatal("release task remains")
			}
		})
	}
}

func TestReleaseFlowRejectsConflictsAndInvalidValues(t *testing.T) {
	tree := adoptWithAutomation(t)
	commit(t, tree.Root)
	valid := map[string]any{"ciWorkflow": "ci.yml", "ciJob": "workflow-result"}

	write(t, tree.Root, ".standards/tasks.project.toml", "[release]\nrun = \"echo own\"\n")
	setRelease(t, tree.Root, valid)
	if _, err := tree.Plan(Request{Mode: "reapply"}); err == nil || !strings.Contains(err.Error(), "release") {
		t.Fatalf("accepted a project release task: %v", err)
	}
	write(t, tree.Root, ".standards/tasks.project.toml", "# リポジトリ固有のタスク。共通の予約名は定義しない。\n")

	// release を選んでいなければ、同じ名前の利用先のファイル（symlink でも）を読まずに残す。
	setRelease(t, tree.Root, nil)
	if err := os.MkdirAll(filepath.Join(tree.Root, releaseDir), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../go.mod", filepath.Join(tree.Root, releasePaths[0])); err != nil {
		t.Fatal(err)
	}
	if plan, err := tree.Plan(Request{Mode: "reapply"}); err != nil || len(plan.Changes) != 0 {
		t.Fatalf("an unselected release read a project file: %+v %v", plan, err)
	}
	if err := os.Remove(filepath.Join(tree.Root, releasePaths[0])); err != nil {
		t.Fatal(err)
	}
	setRelease(t, tree.Root, valid)

	write(t, tree.Root, releasePaths[0], "#!/bin/sh\n")
	if _, err := tree.Plan(Request{Mode: "reapply"}); err == nil || !strings.Contains(err.Error(), "ownership") {
		t.Fatalf("overwrote an unowned script: %v", err)
	}
	if err := os.Remove(filepath.Join(tree.Root, releasePaths[0])); err != nil {
		t.Fatal(err)
	}

	for name, release := range map[string]map[string]any{
		"missing job":      {"ciWorkflow": "ci.yml"},
		"workflow path":    {"ciWorkflow": "../ci.yml", "ciJob": "workflow-result"},
		"newline":          {"ciWorkflow": "ci.yml", "ciJob": "workflow-result", "publishCommand": "echo a\necho b"},
		"empty command":    {"ciWorkflow": "ci.yml", "ciJob": "workflow-result", "verifyCommand": ""},
		"unknown property": {"ciWorkflow": "ci.yml", "ciJob": "workflow-result", "ghRepo": "owner/repo"},
	} {
		setRelease(t, tree.Root, release)
		if _, err := tree.Plan(Request{Mode: "reapply"}); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
}

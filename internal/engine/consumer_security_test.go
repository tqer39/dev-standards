package engine

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
)

// 非公開の利用先の検査コードは配布せず、生成側が保証する契約を検査する。
func TestGeneratedWorkflowsPreserveConsumerPreflightContract(t *testing.T) {
	tree, req := nodeFixture(t)
	p, err := tree.Plan(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Apply(p); err != nil {
		t.Fatal(err)
	}
	write(t, tree.Root, "scripts/check-ci-security.mjs", read(t, ".", "testdata/check-workflow-preflight.mjs"))
	var m Manifest
	if err := json.Unmarshal([]byte(read(t, tree.Root, ".standards/repository.yml")), &m); err != nil {
		t.Fatal(err)
	}
	m.CI.NodePreflight = "scripts/check-ci-security.mjs"
	write(t, tree.Root, ".standards/repository.yml", string(JSON(m)))
	p, err = tree.Plan(Request{Mode: "reapply"})
	if err != nil {
		t.Fatal(err)
	}
	if err := tree.Apply(p); err != nil {
		t.Fatal(err)
	}
	// 元のファイル名を渡し、利用先の既存の判定分岐もそのまま使う。
	const script = `import {readFileSync} from 'node:fs';
import {assertWorkflowSecurity} from './scripts/check-ci-security.mjs';
for (const name of process.argv.slice(1)) {
  assertWorkflowSecurity(readFileSync('.github/workflows/' + name, 'utf8'), name);
  console.log(name + ': passed');
}`
	args := []string{"--input-type=module", "-e", script}
	for _, path := range []string{mainWorkflowPath, versionLagWorkflowPath, dependabotWorkflowPath} {
		args = append(args, filepath.Base(path))
	}
	cmd := exec.Command("node", args...)
	cmd.Dir = tree.Root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("生成物が事前検査の条件に不適合: %v\n%s", err, out)
	}
}

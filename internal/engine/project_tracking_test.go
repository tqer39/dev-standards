package engine

import (
	"errors"
	"strings"
	"testing"

	bundle "github.com/tqer39/dev-standards"
)

func TestSharedGuidanceDeliveryRollbackAndConflict(t *testing.T) {
	for _, tc := range []struct {
		name         string
		instructions string
		automation   bool
		language     string
	}{
		{"direct", "", true, ""},
		{"rulesync", "rulesync", true, ""},
		{"rulesync-only", "rulesync", false, ""},
		{"rulesync-english", "rulesync", true, "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := fixture(t)
			p, err := tree.Plan(Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: tc.automation, Instructions: tc.instructions, InstructionLanguage: tc.language})
			if err != nil {
				t.Fatal(err)
			}
			// 共通ルールを書いた後の失敗でも、初回適用を残さない。
			if err := tree.apply(p, func(i int) error {
				if i == len(p.Changes)-1 {
					return errors.New("書き込み失敗")
				}
				return nil
			}); err == nil {
				t.Fatal("書き込み失敗が成功になった")
			}
			for name, want := range p.Inputs {
				got, err := tree.Read(name)
				if err != nil || !equal(got, want) {
					t.Fatalf("失敗後に入力を復元しなかった: %s %v", name, err)
				}
			}
			if err := tree.Apply(p); err != nil {
				t.Fatal(err)
			}
			shared := read(t, tree.Root, ".standards/rules.md")
			if !strings.Contains(shared, "## PROCESS-PROJECT-TRACKING") || !strings.Contains(shared, "#### 開始・進捗・終了") {
				t.Fatal("進捗更新の手順が配布されていない")
			}
			assertRoadmapTrackingGuidance(t, shared)
			if strings.Count(shared, ":robot: これは AI で書かれています。") != 1 || !strings.Contains(shared, "## PROCESS-AI-DISCLOSURE") {
				t.Fatal("AI の実装関与を明示する共通ルールが配布されていない")
			}
			if !strings.Contains(shared, "## PROCESS-JAPANESE-WRITING") || !strings.Contains(shared, "#### 導入と検証") {
				t.Fatal("日本語の出力に関する共通ルールが配布されていない")
			}
			if !strings.Contains(shared, "## PROCESS-WORKTREE") || !strings.Contains(shared, "#### 作業場所") {
				t.Fatal("worktree での作業に関する共通ルールが配布されていない")
			}
			if !strings.Contains(shared, "## CORE-TYPESCRIPT-TSRS") || !strings.Contains(shared, "#### tsc との併用") {
				t.Fatal("TypeScript の型チェックに関する共通ルールが配布されていない")
			}
			if !strings.Contains(shared, "## CORE-DEPENDABOT-ALERTS") || !strings.Contains(shared, "#### dismiss の条件") {
				t.Fatal("Dependabot アラートの消化に関する共通ルールが配布されていない")
			}
			if !strings.Contains(shared, "## PROCESS-SECRETS-DEPLOY") || !strings.Contains(shared, "#### 人が残る手順") {
				t.Fatal("秘密の値とデプロイの流れに関する共通ルールが配布されていない")
			}
			if tc.instructions == "rulesync" {
				entry := read(t, tree.Root, rulesyncEntryPath)
				if !strings.Contains(entry, `targets: ["*"]`) || !strings.Contains(entry, "`.standards/rules.md`") {
					t.Fatal("全エージェント向けの共通ルール参照がない")
				}
				var m Manifest
				if tc.automation {
					m.AI.Targets = []string{"codexcli"}
				}
				m.AI.Instructions = tc.instructions
				m.AI.Language = tc.language
				write(t, tree.Root, "AGENTS.md", instructionsEntry(m))
			}
			again, err := tree.Plan(Request{Mode: "reapply"})
			if err != nil || len(again.Changes) != 0 || len(again.Conflicts) != 0 {
				t.Fatalf("再適用で差分が生じた: %+v %v", again, err)
			}
			write(t, tree.Root, ".standards/rules.md", shared+"\n利用者の未反映の編集。\n")
			conflict, err := tree.Plan(Request{Mode: "reapply"})
			if err != nil || len(conflict.Conflicts) == 0 {
				t.Fatalf("ルールの手編集を検出しなかった: %+v %v", conflict, err)
			}
			if err := tree.Apply(conflict); err == nil {
				t.Fatal("手編集を上書きした")
			}
			if got := read(t, tree.Root, ".standards/rules.md"); got != shared+"\n利用者の未反映の編集。\n" {
				t.Fatal("衝突時に手編集を保持しなかった")
			}
		})
	}
}

func TestSharedGuidanceUpgradeFromPreviousGuidance(t *testing.T) {
	type upgradeCase struct {
		name, rule, version, localSettings string
	}
	roadmapLocal := "# 利用先の進捗設定\n\n利用先固有の roadmap の取り組み。\n"
	cases := []upgradeCase{}
	for _, rule := range []string{"PROCESS-PROJECT-TRACKING", "PROCESS-AI-DISCLOSURE", "PROCESS-JAPANESE-WRITING", "PROCESS-WORKTREE", "CORE-TYPESCRIPT-TSRS", "CORE-DEPENDABOT-ALERTS", "PROCESS-SECRETS-DEPLOY", "PROCESS-MAIN-DIRECT-RELEASE"} {
		cases = append(cases, upgradeCase{rule, rule, "0.4.18", roadmapLocal})
	}
	// v0.4.50 の Linear 版から更新し、旧 Linear の固有文書が残る利用先。
	// 固有文書は書き換えず、管理先の優先順位と止める条件を共通ルールで配る。
	cases = append(cases, upgradeCase{"PROCESS-PROJECT-TRACKING/legacy-linear-local", "PROCESS-PROJECT-TRACKING", "0.4.50",
		"# Linear によるプロジェクト管理\n\n| 管理先 | Linear |\n| 状態 | `Todo` → `In Progress` → `In Review` → `Done` |\n"})
	for _, tc := range cases {
		rule := tc.rule
		t.Run(tc.name, func(t *testing.T) {
			tree := adoptWithAutomation(t)
			path := ".standards/rules.md"
			shared := read(t, tree.Root, path)
			before, removed, ok := strings.Cut(shared, "\n## "+rule+"\n")
			if !ok {
				t.Fatal("更新元に対象の共通ルールがない")
			}
			if _, after, found := strings.Cut(removed, "\n## "); found {
				before += "\n## " + after
			}
			if rule == "PROCESS-PROJECT-TRACKING" {
				// 旧版の管理先（Linear）が残る更新を、ルール未導入からの更新と区別して確かめる。
				before += "\n## PROCESS-PROJECT-TRACKING\n\nLinear Issue に作業の状態と根拠を残す\n\n作業開始・進捗・終了時に Linear を更新する。\n"
			}
			localSettings := tc.localSettings
			write(t, tree.Root, "docs/project-management.md", localSettings)
			write(t, tree.Root, path, before)
			var lock Lock
			var state State
			var manifest Manifest
			if err := strictJSON(read(t, tree.Root, ".standards/lock.json"), &lock); err != nil {
				t.Fatal(err)
			}
			if err := strictJSON(read(t, tree.Root, ".standards/state.json"), &state); err != nil {
				t.Fatal(err)
			}
			if err := bundle.Decode([]byte(read(t, tree.Root, ".standards/repository.yml")), "repository", &manifest); err != nil {
				t.Fatal(err)
			}
			lock.Version = tc.version
			lock.Bundle = strings.Repeat("a", 64)
			state.Bundle = lock.Bundle
			state.Files[path] = file(before)
			manifest.Standard.Version = lock.Version
			write(t, tree.Root, ".standards/lock.json", string(JSON(lock)))
			write(t, tree.Root, ".standards/state.json", string(JSON(state)))
			write(t, tree.Root, ".standards/repository.yml", string(JSON(manifest)))
			plan, err := tree.Plan(Request{Mode: "upgrade"})
			if err != nil {
				t.Fatal(err)
			}
			if err := tree.Apply(plan); err != nil {
				t.Fatal(err)
			}
			if got := read(t, tree.Root, path); got != shared {
				t.Fatal("更新計画で新ルールを配布できなかった")
			}
			assertRoadmapTrackingGuidance(t, read(t, tree.Root, path))
			if got := read(t, tree.Root, "docs/project-management.md"); got != localSettings {
				t.Fatal("更新で利用先の進捗設定を書き換えた")
			}
			again, err := tree.Plan(Request{Mode: "reapply"})
			if err != nil || len(again.Changes) != 0 || len(again.Conflicts) != 0 {
				t.Fatalf("更新後の再適用に差分がある: %+v %v", again, err)
			}
			report, err := tree.Check()
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, result := range report.Results {
				if result.Rule == rule {
					found = true
					if result.Status != "review_required" {
						t.Fatal("外部の遵守確認を実行済みと誤認した")
					}
				}
			}
			if !found {
				t.Fatal("共通ルールの検査結果がない")
			}
		})
	}
}

func assertRoadmapTrackingGuidance(t *testing.T, shared string) {
	t.Helper()
	_, section, ok := strings.Cut(shared, "\n## PROCESS-PROJECT-TRACKING\n")
	if !ok {
		t.Fatal("進捗管理ルールがない")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	for _, want := range []string{
		"tqer39/roadmap", "Claude・Codex・Orca", "コードを書く作業", "`AGENTS.md`",
		"Linear や GitHub Projects には書かない", "`review_required`", "v<version>", "固有設定",
		"Linear や GitHub Projects には書かないことは、このルールが優先する",
		"取り組みとの対応と完了条件にだけ適用する",
		"旧管理先（Linear や GitHub Projects）だけを書いた固有文書が残っている場合",
		"確かめられなければ roadmap も旧管理先も更新せず",
		// 同時作成による重複を作成前の検索だけでは防げないため、作成後の照合を配る。
		"タスクを作ったあとにも、同じ依頼と受入条件を持つ開いたタスクをもう一度探す",
		"開いた候補のうちタスク ID の番号がいちばん小さいものを主タスクとする",
		"日時ではなく ID の番号だけで決める",
		"その重複タスクに主タスクへの相互リンクを付けて、固有の経過と証拠を主タスク側にまとめる",
		"同じ実装を並行して続けず、その担当と分担を確かめてから再開する",
		"重複の閉じ方の具体的な書き方は tqer39/roadmap の `AGENTS.md` を参照する",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("roadmap の運用要件が配布されていない: %s", want)
		}
	}
	for _, obsolete := range []string{"横断 Project", "gh project", "GitHub を更新する", "Linear Issue", "Linear を更新する", "tqer39-team", "SOLO-", "Mac Studio", "実行環境ラベル", "`In Progress`", "`blocked-by`", "uv run roadmap", "先行 Issue", "`canceled`", "作成日時"} {
		if strings.Contains(section, obsolete) {
			t.Errorf("旧運用または利用者固有値が共通ルールに含まれる: %s", obsolete)
		}
	}
}

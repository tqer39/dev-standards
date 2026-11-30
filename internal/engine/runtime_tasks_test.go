package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	bundle "github.com/tqer39/dev-standards"
)

// 古い CLI は業務処理を始めず、hook の標準入力も照合では消費しない。
func TestRuntimeTaskStopsStaleCacheAndPreservesHookInput(t *testing.T) {
	if _, err := exec.LookPath("mise"); err != nil {
		t.Skip("mise が必要")
	}
	tree := adoptWithAutomation(t)
	t.Setenv("MISE_TRUSTED_CONFIG_PATHS", tree.Root)
	cli := filepath.Join(tree.Root, ".standards/cache/dev-standards")
	if runtime.GOOS == "windows" {
		cli += ".exe"
	}
	helper := filepath.Join(t.TempDir(), "helper.go")
	if err := os.WriteFile(helper, []byte(`package main
import ("fmt"; "io"; "os")
func main() {
  if os.Args[1] == "version" { fmt.Println(os.Getenv("TEST_RUNTIME_IDENTITY")); return }
  if os.Args[1] == "runtime-check" { os.Exit(1) }
  if os.Getenv("TEST_HOOK_FAIL") == "1" { os.Exit(2) }
  if err := os.WriteFile("invoked", []byte("invoked"), 0600); err != nil { panic(err) }
  io.Copy(os.Stdout, os.Stdin)
}
`), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "helper")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", binary, helper).CombinedOutput(); err != nil {
		t.Fatalf("helper: %s %v", out, err)
	}
	install := func(identity string) {
		t.Helper()
		t.Setenv("TEST_RUNTIME_IDENTITY", identity)
		if _, err := os.Stat(cli); err == nil {
			return
		}
		data, err := os.ReadFile(binary)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(cli), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cli, data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	run := func(task string) (string, error) {
		cmd := exec.Command("mise", "run", task)
		cmd.Dir = tree.Root
		cmd.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart"}`)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, identity := range []string{"", "dev-standards 0.0.1 bundle=" + bundle.Digest(), "dev-standards " + bundle.Version + " bundle=" + strings.Repeat("a", 64)} {
		if identity != "" {
			install(identity)
		}
		for _, task := range []string{"standards:prepare", "standards:feedback", "standards:check", "format:check"} {
			out, err := run(task)
			if err == nil || !strings.Contains(out, "mise run standards:cache-install") {
				t.Fatalf("%s が古い CLI を拒否しない: %v %s", task, err, out)
			}
			if _, err := os.Stat(filepath.Join(tree.Root, "invoked")); !os.IsNotExist(err) {
				t.Fatal("古い CLI で処理を実行した")
			}
		}
	}
	install("dev-standards " + bundle.Version + " bundle=" + bundle.Digest())
	out, err := run("standards:prepare")
	if err != nil || !strings.Contains(out, `{"hook_event_name":"SessionStart"}`) {
		t.Fatalf("hook の入力が届かない: %v %s", err, out)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command, CommandWindows string }
		}
	}
	if err := json.Unmarshal([]byte(read(t, tree.Root, codexHooksPath)), &settings); err != nil {
		t.Fatal(err)
	}
	hook := settings.Hooks["SessionStart"][0].Hooks[0]
	runHook := func() (string, error) {
		cmd := exec.Command("bash", "-c", hook.Command)
		if runtime.GOOS == "windows" {
			// cmd.exe の特殊な引数解釈で二重に引用しないよう、PowerShell 本体を直接起動する。
			script, ok := strings.CutPrefix(hook.CommandWindows, `powershell -NoProfile -Command "`)
			if !ok || !strings.HasSuffix(script, `"`) {
				t.Fatal("Windows hook の起動形式が不正")
			}
			cmd = exec.Command("powershell", "-NoProfile", "-Command", strings.TrimSuffix(script, `"`))
		}
		cmd.Dir = filepath.Join(tree.Root, "child")
		cmd.Stdin = strings.NewReader(`{"hook_event_name":"Stop","stop_hook_active":true}`)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		output, err := cmd.Output()
		if err != nil {
			return stderr.String(), err
		}
		return string(output), nil
	}
	if err := os.Mkdir(filepath.Join(tree.Root, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	if output, err := runHook(); err != nil || !json.Valid([]byte(output)) {
		t.Fatalf("hook の標準出力が JSON でない: %v %s", err, output)
	}
	t.Setenv("TEST_HOOK_FAIL", "1")
	if output, err := runHook(); err == nil {
		t.Fatal("CLI hook の失敗を無視した")
	} else if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 {
		t.Fatalf("CLI hook の終了コードを変えた: %v %s", err, output)
	}
	t.Setenv("TEST_HOOK_FAIL", "")
	// ロックだけが変わった場合も、生成時の固定値には頼らず検出する。
	lock := read(t, tree.Root, ".standards/lock.json")
	write(t, tree.Root, ".standards/lock.json", strings.Replace(lock, bundle.Version, "0.0.1", 1))
	if out, err := run("standards:prepare"); err == nil || !strings.Contains(out, "standards:cache-install") {
		t.Fatalf("ロックの変更を検出しない: %v %s", err, out)
	}
	if output, err := runHook(); err == nil {
		t.Fatal("不一致でも hook を実行した")
	} else if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("不一致で Stop を繰り返しブロックしうる: %v %s", err, output)
	}
}

func TestRuntimeTaskRegenerationAndExistingInstall(t *testing.T) {
	for _, location := range []string{"共通", "mise.toml", ".standards/tasks.project.toml"} {
		t.Run(location, func(t *testing.T) {
			tree := fixture(t)
			local := location != "共通"
			if local {
				header := "[\"standards:install\"]"
				if location == "mise.toml" {
					header = "[tasks.\"standards:install\"]"
				}
				write(t, tree.Root, location, header+"\nrun = 'echo existing'\n")
			}
			p, err := tree.Plan(Request{Mode: "adopt", Profile: "go", DecisionPath: "decision.md", Automation: true})
			if err != nil {
				t.Fatal(err)
			}
			injected := errors.New("書き込み失敗")
			if err := tree.apply(p, func(i int) error {
				if i == 4 {
					return injected
				}
				return nil
			}); !errors.Is(err, injected) {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(tree.Root, ".standards/tasks.standards.toml")); !os.IsNotExist(err) {
				t.Fatal("失敗した適用がタスクを残した")
			}
			if err := tree.Apply(p); err != nil {
				t.Fatal(err)
			}
			var tasks map[string]struct {
				Run        string
				RunWindows string `toml:"run_windows"`
				Depends    []string
			}
			text := read(t, tree.Root, ".standards/tasks.standards.toml")
			if _, err := toml.Decode(text, &tasks); err != nil {
				t.Fatal(err)
			}
			if _, ok := tasks["standards:install"]; ok == local {
				t.Fatal("固有の install タスクを置き換えた")
			}
			for name, task := range tasks {
				if strings.Contains(task.Run, "./.standards/cache/dev-standards ") && name != "standards:runtime-check" {
					if !contains(task.Depends, "standards:runtime-check") || !strings.Contains(task.RunWindows, "cache\\dev-standards.exe") {
						t.Fatalf("%s に照合がない", name)
					}
				}
			}
			commit(t, tree.Root)
			again, err := tree.Plan(Request{Mode: "reapply"})
			if err != nil || len(again.Changes) != 0 {
				t.Fatalf("再適用: %+v %v", again, err)
			}
			write(t, tree.Root, ".standards/tasks.standards.toml", text+"# 手編集\n")
			conflict, err := tree.Plan(Request{Mode: "reapply"})
			if err != nil || len(conflict.Conflicts) != 1 || tree.Apply(conflict) == nil {
				t.Fatalf("衝突を保持しない: %+v %v", conflict, err)
			}
		})
	}
}

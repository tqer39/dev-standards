package engine

import (
	"fmt"
	"path"
	"strings"

	"github.com/BurntSushi/toml"
	bundle "github.com/tqer39/dev-standards"
)

func componentFile(c Component, name string) string { return path.Join(c.Path, name) }

func validatePythonTools(cfg map[string]any) error {
	tools, ok := cfg["tools"].(map[string]any)
	if !ok {
		return fmt.Errorf("python-uv requires an explicit tools table with pinned python and uv")
	}
	for _, name := range []string{"python", "uv"} {
		version, ok := tools[name].(string)
		if !ok || !pinnedGo(version) {
			return fmt.Errorf("tools.%s must be an exact x.y.z version", name)
		}
	}
	return nil
}

func validatePythonInputs(p *Plan, c Component) error {
	project := p.Inputs[componentFile(c, "pyproject.toml")]
	lock := p.Inputs[componentFile(c, "uv.lock")]
	if !project.Exists || !lock.Exists || strings.TrimSpace(lock.Content) == "" {
		return fmt.Errorf("python-uv requires pyproject.toml and an existing uv.lock in the component directory")
	}
	var cfg struct {
		Project struct {
			Name string `toml:"name"`
		} `toml:"project"`
		Build struct {
			Backend string `toml:"build-backend"`
		} `toml:"build-system"`
		Tool struct {
			UV struct {
				Workspace map[string]any `toml:"workspace"`
			} `toml:"uv"`
		} `toml:"tool"`
	}
	if _, err := toml.Decode(project.Content, &cfg); err != nil {
		return inputError(componentFile(c, "pyproject.toml"), project.Content, err)
	}
	if cfg.Project.Name == "" || cfg.Build.Backend == "" || cfg.Tool.UV.Workspace != nil {
		return fmt.Errorf("python-uv supports one buildable package, without a uv workspace")
	}
	var parsedLock map[string]any
	if _, err := toml.Decode(lock.Content, &parsedLock); err != nil {
		return inputError(componentFile(c, "uv.lock"), lock.Content, err)
	}
	if _, ok := parsedLock["version"].(int64); !ok {
		return fmt.Errorf("uv.lock must declare an integer version")
	}
	return nil
}

// uvLockViolations lists the packages uv would fetch from anywhere but PyPI,
// or without a sha256 hash. Editable, virtual and directory sources are exempt
// only when local confirms the directory is inside the repository.
func uvLockViolations(content string, local func(string) bool) ([]string, error) {
	var lock struct {
		Package []struct {
			Name   string           `toml:"name"`
			Source map[string]any   `toml:"source"`
			Sdist  map[string]any   `toml:"sdist"`
			Wheels []map[string]any `toml:"wheels"`
		} `toml:"package"`
	}
	if _, err := toml.Decode(content, &lock); err != nil {
		return nil, err
	}
	var found []string
	for _, pkg := range lock.Package {
		directory, isLocal := "", false
		for _, kind := range []string{"editable", "virtual", "directory"} {
			if v, ok := pkg.Source[kind]; ok {
				directory, _ = v.(string)
				isLocal = true
			}
		}
		if isLocal {
			if len(pkg.Source) != 1 || !local(directory) {
				found = append(found, pkg.Name)
			}
			continue
		}
		ok := pkg.Source["registry"] == "https://pypi.org/simple"
		files := pkg.Wheels
		if pkg.Sdist != nil {
			files = append([]map[string]any{pkg.Sdist}, files...)
		}
		for _, f := range files {
			url, _ := f["url"].(string)
			hash, _ := f["hash"].(string)
			if !strings.HasPrefix(url, "https://files.pythonhosted.org/") || !strings.HasPrefix(hash, "sha256:") {
				ok = false
			}
		}
		if !ok {
			found = append(found, pkg.Name)
		}
	}
	return found, nil
}

// Project extensions add checks without replacing the required language tasks.
func componentTasks(c Component, project string) string {
	base := tasks()
	if c.Profile == "python-uv" {
		base = fmt.Sprintf(`[bootstrap]
run = "uv sync --locked --project %s"

[lint]
run = "uv run --locked --project %s ruff check %s"

[format]
run = "uv run --locked --project %s ruff format %s"

["format:check"]
run = "uv run --locked --project %s ruff format --check %s"

[test]
run = "uv run --locked --project %s pytest %s"

[build]
run = "uv build --project %s --out-dir %s"

[check]
depends = ["standards:check", "lint", "format:check", "test", "build"]

["standards:check"]
run = "dev-standards check"

["standards:plan"]
run = "dev-standards plan"

["standards:verify"]
run = "dev-standards verify"
`, c.Path, c.Path, c.Path, c.Path, c.Path, c.Path, c.Path, c.Path, c.Path, c.Path, componentFile(c, "dist"))
	}
	if c.Profile == "node-npm" {
		base = nodeTasks(c)
	}
	if c.Profile == "mise-project" {
		base = projectTasks()
	}
	var extensions map[string]any
	_, _ = toml.Decode(project, &extensions) // Plan validates the same source first.
	for _, task := range []string{"bootstrap", "lint", "format", "format:check", "test", "build"} {
		extension := "project:" + task
		if _, ok := extensions[extension]; !ok {
			continue
		}
		if c.Profile == "node-npm" && task == "bootstrap" {
			install := "npm --prefix " + c.Path + " ci --ignore-scripts"
			base = strings.Replace(base, fmt.Sprintf("[bootstrap]\nrun = %q", install), fmt.Sprintf("[bootstrap]\ndepends = [%q]\ndepends_post = [%q]\nrun = %q", "standards:bootstrap:npm", extension, "echo npm dependencies installed"), 1)
			base += fmt.Sprintf("\n[\"standards:bootstrap:npm\"]\nrun = %q\n", install)
			continue
		}
		header := "[" + task + "]\n"
		if strings.Contains(task, ":") {
			header = "[\"" + task + "\"]\n"
		}
		base = strings.Replace(base, header, header+fmt.Sprintf("depends = [%q]\n", extension), 1)
	}
	return base + `
["standards:version"]
description = "ロックに記録した dev-standards の適用版を表示"
run = """{% set lock = read_json(path='.standards/lock.json') %}{% if lock.version is matching(pat="^[0-9]+[.][0-9]+[.][0-9]+$") %}echo "dev-standards 適用版: {{ lock.version }}"{% else %}exit 2{% endif %}"""
`
}

func componentWorkflow(m Manifest, project string) string {
	workflow := strings.ReplaceAll(projectWorkflow, "STANDARDS_VERSION", bundle.Version)
	if m.CI.NodePreflight != "" {
		// 利用先の事前検査がキャッシュを禁止していても、版更新で制限を緩和しない。
		workflow = strings.Replace(workflow, supplyChainCacheRestore, "", 1)
		workflow = strings.Replace(workflow, supplyChainCacheSave, "", 1)
	}
	if len(m.CI.PushBranches) > 0 {
		branches := make([]string, len(m.CI.PushBranches))
		for i, branch := range m.CI.PushBranches {
			branches[i] = strings.TrimSpace(string(JSON(branch)))
		}
		events := "on:\n  push:\n    branches: [" + strings.Join(branches, ", ") + "]\n  pull_request:\n  workflow_dispatch:"
		workflow = strings.Replace(workflow, "on: [push, pull_request]", events, 1)
	}
	if m.CI.NodePreflight != "" {
		// Every job runs the preflight right after checkout: a project's preflight
		// may reject a job that has any other step before it.
		const checkout = "        with:\n          persist-credentials: false\n"
		workflow = strings.ReplaceAll(workflow, checkout, checkout+"      - run: node "+m.CI.NodePreflight+"\n")
	}
	if len(m.Companions) > 0 {
		workflow = strings.Replace(workflow, "      - run: mise run build\n", "      - run: mise run build\n      - run: mise run standards:companions\n", 1)
		for _, c := range m.Companions {
			if c.Profile == "swift" {
				workflow = strings.Replace(workflow, "runs-on: ubuntu-24.04", "runs-on: macos-26", 1)
			}
		}
	}
	// The template lists the codexcli delivery set; the CI must match the actual ownership.
	quoted := func(paths []string) string { return "'" + strings.Join(paths, "', '") + "'" }
	workflow = strings.Replace(workflow, quoted(automationPaths), quoted(append(automationPathsFor(m), releasePathsFor(m)...)), 1)
	if m.Components[0].Profile == "go" {
		return strings.Replace(workflow, "# cspell:words pathlib", "# cspell:words gofmt pathlib", 1)
	}
	workflow = strings.Replace(workflow, "  workflow-result:", "  standards-check:", 1)
	if m.Components[0].Profile == "node-npm" {
		// npm scripts need node_modules, unlike uv run and go which fetch on demand.
		bootstrap := "      - run: npm ci --ignore-scripts --prefix " + m.Components[0].Path + "\n"
		var extensions map[string]any
		_, _ = toml.Decode(project, &extensions)
		if _, ok := extensions["project:bootstrap"]; ok {
			bootstrap += "      - run: mise run project:bootstrap\n"
		}
		workflow = strings.Replace(workflow, "      - run: mise run lint\n", bootstrap+"      - run: mise run lint\n", 1)
	}
	if m.Components[0].Profile == "mise-project" {
		workflow = strings.Replace(workflow, "      - run: mise run lint\n", "      - run: mise run bootstrap\n      - run: mise run lint\n", 1)
	}
	return strings.Replace(workflow, "      - run: gofmt -l . > /tmp/formatting && test ! -s /tmp/formatting", "      - run: mise run format:check", 1)
}

func componentInputs(c Component) []string {
	switch c.Profile {
	case "python-uv":
		return []string{componentFile(c, "pyproject.toml"), componentFile(c, "uv.lock")}
	case "node-npm":
		return []string{componentFile(c, "package.json"), componentFile(c, "package-lock.json")}
	}
	return nil
}

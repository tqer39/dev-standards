package engine

import (
	"fmt"

	"github.com/BurntSushi/toml"
	bundle "github.com/tqer39/dev-standards"
)

func installGoResult(p *Plan, component string) Result {
	r := Result{"CORE-BOOTSTRAP", "install-go", component, "pass", "standards:install has no incompatible Go override"}
	profile, err := bundle.ResolveProfile("go")
	if err != nil {
		r.Status, r.Evidence = "fail", "cannot resolve the required Go version"
		return r
	}
	minimum := profile.Tools["go"]
	for _, source := range []struct {
		path   string
		nested bool
	}{{".standards/mise.project.toml", true}, {".standards/tasks.project.toml", false}} {
		var cfg map[string]any
		if _, err := toml.Decode(p.Inputs[source.path].Content, &cfg); err != nil {
			r.Status, r.Evidence = "fail", "cannot parse the standards:install task configuration"
			return r
		}
		if source.nested {
			cfg, _ = cfg["tasks"].(map[string]any)
		}
		task, _ := cfg["standards:install"].(map[string]any)
		tools, _ := task["tools"].(map[string]any)
		value, exists := tools["go"]
		if !exists {
			continue
		}
		version, ok := value.(string)
		if !ok || !pinnedGo(version) || !nonDowngrade(minimum, version) {
			// 固有タスクの意味を推測して書き換えず、修正する正本だけを示す。
			r.Status = "fail"
			r.Evidence = fmt.Sprintf("%s: standards:install tools.go must be an exact version >= %s; set tools = { go = %q }, then run dev-standards plan, apply, and check to regenerate mise.toml", source.path, minimum, minimum)
			return r
		}
	}
	return r
}

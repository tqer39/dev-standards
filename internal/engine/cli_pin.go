package engine

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
	bundle "github.com/tqer39/dev-standards"
)

const cliTool = "go:github.com/" + bundle.Repository + "/cmd/dev-standards"

var cliPinPattern = regexp.MustCompile(`(?:"` + regexp.QuoteMeta(cliTool) + `"|'` + regexp.QuoteMeta(cliTool) + `')[ \t]*=[ \t]*["']v?([0-9]+\.[0-9]+\.[0-9]+)["']`)

// upgradeCLIPin は、正本の [tools] に固定した dev-standards の CLI をこの CLI の版に上げる。
// 適用版だけを上げると、PATH の古い CLI がロックを拒否する。
// 固定していない利用先と、x.y.z でない指定（latest など）には触れない。
func upgradeCLIPin(content string) (string, error) {
	pinned, cfg, err := cliPin(content)
	if err != nil || pinned == "" {
		return content, err
	}
	version := strings.TrimPrefix(pinned, "v")
	if !pinnedGo(version) || version == bundle.Version {
		return content, nil
	}
	if !nonDowngrade(version, bundle.Version) {
		return "", fmt.Errorf("the dev-standards CLI pinned in .standards/mise.project.toml is newer than this CLI; plan the upgrade with the pinned version")
	}
	cfg["tools"].(map[string]any)[cliTool] = strings.TrimSuffix(pinned, version) + bundle.Version
	// コメントと書式を残すため文字列で置き換え、コメントや別の表の同じ記述を変えていないことを解析結果で確かめる。
	for _, at := range cliPinPattern.FindAllStringSubmatchIndex(content, -1) {
		candidate := content[:at[2]] + bundle.Version + content[at[3]:]
		if _, got, err := cliPin(candidate); err == nil && reflect.DeepEqual(got, cfg) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("cannot update the dev-standards CLI pin in .standards/mise.project.toml; set it to %s by hand", bundle.Version)
}

func cliPin(content string) (string, map[string]any, error) {
	var cfg map[string]any
	if _, err := toml.Decode(content, &cfg); err != nil {
		return "", nil, inputError(".standards/mise.project.toml", content, err)
	}
	tools, _ := cfg["tools"].(map[string]any)
	pinned, _ := tools[cliTool].(string)
	return pinned, cfg, nil
}

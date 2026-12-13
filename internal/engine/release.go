package engine

import (
	"fmt"
	"path"

	"github.com/BurntSushi/toml"
	bundle "github.com/tqer39/dev-standards"
)

// Release selects the main-direct release flow: commits go straight to main
// and `mise run release` creates the tag and the GitHub Release. Each field is
// passed to the generated release task as the environment variable of the
// same meaning in templates/release/release.sh.
type Release struct {
	CIWorkflow     string `json:"ciWorkflow"`
	CIJob          string `json:"ciJob"`
	VersionCommand string `json:"versionCommand,omitempty"`
	PublishCommand string `json:"publishCommand,omitempty"`
	VerifyCommand  string `json:"verifyCommand,omitempty"`
}

const releaseDir = ".standards/release"

// releasePaths are the scripts delivered with the release flow. The task runs
// them with bash, so they need no executable mode.
var releasePaths = []string{releaseDir + "/release.sh", releaseDir + "/release-lib.sh", releaseDir + "/release-verify-go.sh", releaseDir + "/release-dispatch.sh"}

func releasePathsFor(m Manifest) []string {
	if m.Release == nil {
		return nil
	}
	return releasePaths
}

// releaseTask is the release task appended to the generated task file.
// The schema keeps control characters out of the values, so %q writes
// escapes that TOML basic strings also accept.
func releaseTask(r *Release) string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf(`
[release]
description = "main の HEAD を検証して tag と GitHub Release を作る（.standards/repository.yml の release）"
usage = '''
arg "<version>" help="公開する版（vX.Y.Z）"
flag "--dry-run" help="確認だけを行い、tag と Release を作らない"
'''
shell = "bash -c"
env.RELEASE_CI_WORKFLOW = %q
env.RELEASE_CI_JOB = %q
env.RELEASE_VERSION_CMD = %q
env.RELEASE_PUBLISH_CMD = %q
env.RELEASE_VERIFY_CMD = %q
run = '''
args=("${usage_version?}")
if [ "${usage_dry_run:-false}" = true ]; then args+=(--dry-run); fi
bash %s/release.sh "${args[@]}"
'''
`, r.CIWorkflow, r.CIJob, r.VersionCommand, r.PublishCommand, r.VerifyCommand, releaseDir)
}

// validateReleaseTask keeps the generated release task the only definition of
// that name, since mise would otherwise pick one of them silently.
func validateReleaseTask(m Manifest, project, miseLocal string) error {
	if m.Release == nil {
		return nil
	}
	var tasks map[string]any
	if _, err := toml.Decode(project, &tasks); err != nil {
		return inputError(".standards/tasks.project.toml", project, err)
	}
	if _, ok := tasks["release"]; ok {
		return fmt.Errorf("reserved task in tasks.project.toml: release; release in repository.yml generates it")
	}
	meta, err := toml.Decode(normalized(miseLocal), &map[string]any{})
	if err != nil {
		return inputError("mise project configuration", miseLocal, err)
	}
	if meta.IsDefined("tasks", "release") {
		return fmt.Errorf("reserved task release already exists; release in repository.yml generates it")
	}
	return nil
}

// releaseFiles delivers the release scripts while release is selected and
// removes the owned copies once it is no longer selected.
func releaseFiles(p *Plan, desired map[string]Snapshot, m Manifest, read func(string) (Snapshot, error)) error {
	var previous State
	if p.Inputs[".standards/state.json"].Exists {
		if err := strictJSON(p.Inputs[".standards/state.json"].Content, &previous); err != nil {
			return inputError(".standards/state.json", p.Inputs[".standards/state.json"].Content, err)
		}
	}
	for _, name := range releasePaths {
		_, owned := previous.Files[name]
		if m.Release == nil {
			if owned {
				desired[name] = Snapshot{}
			}
			// 選んでいなければ、同じ名前の利用先のファイルは読まずに残す。
			continue
		}
		current, err := read(name)
		if err != nil {
			return err
		}
		if current.Exists && !owned {
			return fmt.Errorf("existing %s needs ownership resolution", name)
		}
		desired[name] = file(bundle.Read("templates/release/" + path.Base(name)))
	}
	return nil
}

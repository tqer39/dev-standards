package engine

import (
	_ "embed"
	"strings"
)

const dependabotWorkflowPath = ".github/workflows/dev-standards-dependabot-alerts.yml"

// 期限判定の Python は既存の version-lag と同じ runner 標準環境だけを使う。
//
//go:embed dependabot_alerts.py
var dependabotScript string

func dependabotWorkflowFor(m Manifest) string {
	workflow := `# cspell:words functools urllib fromisoformat astimezone fullmatch isinstance urlsplit splitlines maxsize rubygems RUBYGEMS startswith timedelta isoformat
name: Dev Standards Dependabot Alerts
on:
  schedule:
    - cron: '43 0 * * *'
  workflow_dispatch:
permissions:
  contents: read
  vulnerability-alerts: read
jobs:
  dependabot-alerts:
    runs-on: ubuntu-24.04
    timeout-minutes: 10
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
          fetch-depth: 0
          ref: ${{ github.event.repository.default_branch }}
`
	if m.CI.NodePreflight != "" {
		// 利用先の検査はイベント式を禁止するため、既定ブランチの選択は検査後に行う。
		workflow = strings.Replace(workflow, "          ref: ${{ github.event.repository.default_branch }}\n", "", 1)
		workflow += "      - run: node " + m.CI.NodePreflight + "\n" + strings.Replace(dependabotNodeSetup, "COMPONENT_PATH", m.Components[0].Path, 1)
	}
	workflow += `      - name: 期限を過ぎた Dependabot アラートを確認
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          python3 - <<'PYTHON'
`
	for _, line := range strings.Split(strings.TrimSpace(dependabotScript), "\n") {
		if line != "" {
			workflow += "          " + line
		}
		workflow += "\n"
	}
	return workflow + "          PYTHON\n"
}

const dependabotNodeSetup = `      - name: 既定ブランチを選択
        run: |
          python3 - <<'PYTHON'
          import json
          import os
          import subprocess
          import sys
          try:
              with open(os.environ['GITHUB_EVENT_PATH']) as event_file:
                  branch = json.load(event_file)['repository']['default_branch']
              subprocess.run(['git', 'checkout', '--quiet', '--detach', 'refs/remotes/origin/' + branch],
                             check=True, capture_output=True)
          except Exception:
              print('::error::既定ブランチを選択できません。')
              sys.exit(1)
          PYTHON
      - uses: jdx/mise-action@6be3c7ed4c21d4f76b208d351d95aac273ebb76d # v5.2.4
        with:
          version: 2026.10.24
          install_args: node
          cache: false
      - run: npm ci --ignore-scripts --prefix COMPONENT_PATH
`

package engine

import (
	_ "embed"
	"strings"
)

const dependabotWorkflowPath = ".github/workflows/dev-standards-dependabot-alerts.yml"

// Python は既存の version-lag と同じ runner 標準環境を使い、追加依存を導入しない。
//
//go:embed dependabot_alerts.py
var dependabotScript string

func dependabotWorkflowFor(m Manifest) string {
	workflow := `name: Dev Standards Dependabot Alerts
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
		workflow += "      - run: node " + m.CI.NodePreflight + "\n"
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

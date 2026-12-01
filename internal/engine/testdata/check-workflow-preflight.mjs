import assert from 'node:assert/strict';

// 利用先固有のコードを持ち込まず、共通生成物が満たす事前検査の契約だけを確認する。
export function assertWorkflowSecurity(source, name) {
  assert.match(source, /permissions:\s*\n\s+contents: read/);
  assert.doesNotMatch(source, /secrets\.|\$\{\{\s*github\.event\./);
  for (const job of source.split(/^  [\w-]+:\s*$/m).slice(1)) {
    if (!job.includes('uses: actions/checkout@')) continue;
    const steps = job.split(/^      - /m).slice(1);
    assert.match(steps[0], /^uses: actions\/checkout@[a-f0-9]{40}\b/);
    assert.match(steps[0], /persist-credentials: false/);
    assert.equal(steps[1].trim(), 'run: node scripts/check-ci-security.mjs');
  }
  if (name === 'dev-standards-dependabot-alerts.yml') {
    assert.match(source, /run: npm ci --ignore-scripts --prefix [\w./-]+\n/);
    assert.doesNotMatch(source, /cache:\s*(?:true|npm)|continue-on-error:/);
  }
}

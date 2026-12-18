const {readFileSync} = require('node:fs')

const ALLOWED_TYPES = [
  'feat',
  'fix',
  'docs',
  'style',
  'refactor',
  'perf',
  'test',
  'build',
  'ci',
  'chore',
  'revert',
]

// Conventional Commits 1.0.0: <type>[(<scope>)][!]: <description>
const CONVENTIONAL_RE = new RegExp(
  `^(?:${ALLOWED_TYPES.join('|')})(?:\\([a-zA-Z0-9_./-]+\\))?!?: .+`,
)

// Standard Git auto-generated commit headers that should pass unchanged.
const EXEMPT_RE = /^(?:Merge (?:branch|pull request|remote-tracking branch|tag) |Revert "|(?:fixup|squash|amend)! )/

function extractHeader(raw) {
  const lines = raw.replace(/\r\n/g, '\n').split('\n')
  for (const line of lines) {
    const trimmed = line.trim()
    if (!trimmed || trimmed.startsWith('#')) continue
    return trimmed
  }
  return ''
}

function validateCommitMessage(raw) {
  const header = extractHeader(raw)
  if (!header) {
    return {ok: false, reason: '提交信息不能为空。', header}
  }
  if (EXEMPT_RE.test(header)) {
    return {ok: true, header}
  }
  if (!CONVENTIONAL_RE.test(header)) {
    return {
      ok: false,
      header,
      reason: [
        `提交信息不符合 Conventional Commits 规范: "${header}"`,
        `格式: <type>[optional scope][!]: <description>`,
        `允许的 type: ${ALLOWED_TYPES.join(', ')}`,
        `示例:`,
        `  feat(hostd): auto-provision remote wuwei-hostd over SSH`,
        `  fix(acp): handle fallback when wuwei-hostd is disabled`,
        `  chore(ci): enforce rust clippy and tests in pre-commit`,
      ].join('\n'),
    }
  }
  return {ok: true, header}
}

if (require.main === module) {
  const file = process.argv[2]
  if (!file) {
    console.error('commit-msg: missing commit message file argument')
    process.exit(1)
  }
  const raw = readFileSync(file, 'utf8')
  const result = validateCommitMessage(raw)
  if (!result.ok) {
    console.error('commit-msg:', result.reason)
    process.exit(1)
  }
}

module.exports = {ALLOWED_TYPES, extractHeader, validateCommitMessage}

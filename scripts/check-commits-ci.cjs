const {execFileSync} = require('node:child_process')
const {validateCommitMessage} = require('./commit-msg.cjs')

const prTitle = process.env.PR_TITLE
if (prTitle) {
  const res = validateCommitMessage(prTitle)
  if (!res.ok) {
    console.error('CI PR title check failed:\n' + res.reason)
    process.exit(1)
  }
  console.log('PR title OK:', res.header)
  process.exit(0)
}

const range = process.argv[2] || 'HEAD~1..HEAD'
const raw = execFileSync('git', ['log', '--format=%H%x1f%s%x1e', range], {encoding: 'utf8'})
const entries = raw
  .split('\x1e')
  .map(s => s.trim())
  .filter(Boolean)

if (!entries.length) {
  console.log('No commits to validate in range:', range)
  process.exit(0)
}

let failed = false
for (const entry of entries) {
  const [sha, subject = ''] = entry.split('\x1f')
  const res = validateCommitMessage(subject)
  if (!res.ok) {
    console.error(`Commit ${sha.slice(0, 8)} failed:\n${res.reason}\n`)
    failed = true
  } else {
    console.log(`OK ${sha.slice(0, 8)}: ${res.header}`)
  }
}

if (failed) process.exit(1)

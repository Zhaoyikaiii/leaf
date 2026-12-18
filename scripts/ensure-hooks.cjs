const {execFileSync} = require('node:child_process')
const {chmodSync, existsSync} = require('node:fs')
const {join} = require('node:path')

function ensureHooks() {
  try {
    const current = execFileSync('git', ['config', '--local', '--get', 'core.hooksPath'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    }).trim()
    if (current !== '.githooks') {
      execFileSync('git', ['config', '--local', 'core.hooksPath', '.githooks'], {stdio: 'ignore'})
    }
  } catch {
    try {
      execFileSync('git', ['config', '--local', 'core.hooksPath', '.githooks'], {stdio: 'ignore'})
    } catch {
      return
    }
  }
  if (process.platform !== 'win32') {
    for (const name of ['pre-commit', 'commit-msg']) {
      const p = join('.githooks', name)
      if (existsSync(p)) {
        try {
          chmodSync(p, 0o755)
        } catch {}
      }
    }
  }
}

ensureHooks()

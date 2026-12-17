const {execFileSync} = require('node:child_process')
const {lstatSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync} = require('node:fs')
const {tmpdir} = require('node:os')
const {join, resolve} = require('node:path')

function git(args, input) {
  return execFileSync('git', args, {input, encoding: 'utf8', stdio: ['pipe', 'pipe', 'inherit']})
}

function check() {
  // Treat renames as deletion + addition so moving a file out of viewer also runs lint.
  const changed = new Set(git(['diff', '--cached', '--no-renames', '--name-only', '-z']).split('\0'))
  const viewer = [...changed].some(file => file.startsWith('viewer/') && !file.endsWith('.md'))
  const go = git(['ls-files', '-z', '--', '*.go']).split('\0').filter(file => file && changed.has(file))
  if (!go.length && !viewer) return

  const dir = mkdtempSync(join(tmpdir(), 'leaf-commit-'))
  try {
    // Check the index, including partially staged files, without stashing local edits.
    const viewerFiles = viewer ? git(['ls-files', '-z', '--', 'viewer/']) : ''
    const paths = go.map(file => file + '\0').join('') + viewerFiles
    git(['checkout-index', '--prefix=' + dir.replaceAll('\\', '/') + '/', '-z', '--stdin'], paths)
    for (const file of go) {
      const staged = join(dir, file)
      if (!lstatSync(staged).isFile()) continue
      const formatted = execFileSync('gofmt', [staged], {stdio: ['ignore', 'pipe', 'inherit'], maxBuffer: 16 * 1024 * 1024})
      if (formatted.equals(readFileSync(staged))) continue
      // Let Git account for line endings and unstaged file mode changes.
      if (git(['--literal-pathspecs', 'diff', '--name-only', '-z', '--', file])) {
        throw Error(`部分暂存的 ${file} 需要 gofmt。请先格式化，再暂存要提交的改动。`)
      }
      writeFileSync(file, formatted)
      git(['--literal-pathspecs', 'add', '--', file])
      console.log('gofmt', file)
    }
    if (viewerFiles) {
      const cwd = join(dir, 'viewer')
      symlinkSync(resolve('viewer/node_modules'), join(cwd, 'node_modules'), 'junction')
      execFileSync('just', ['--justfile', resolve('justfile'), '--working-directory', dir, 'lint-viewer'], {stdio: 'inherit'})
    }
  } finally {
    rmSync(dir, {recursive: true, force: true})
  }
}

try {
  check()
} catch (error) {
  console.error('pre-commit:', error.message)
  process.exitCode = 1
}

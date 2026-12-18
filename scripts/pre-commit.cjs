const {execFileSync} = require('node:child_process')
const {existsSync, lstatSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync} = require('node:fs')
const {tmpdir} = require('node:os')
const {join, resolve} = require('node:path')

function git(args, input) {
  return execFileSync('git', args, {input, encoding: 'utf8', stdio: ['pipe', 'pipe', 'inherit']})
}

function hasCommand(cmd) {
  try {
    execFileSync(cmd, ['--version'], {stdio: 'ignore'})
    return true
  } catch {
    return false
  }
}

function formatStagedFile(dir, file, formatter, args, useStdin, fixHint) {
  const staged = join(dir, file)
  if (!existsSync(staged) || !lstatSync(staged).isFile()) return
  const original = readFileSync(staged)
  const formatted = useStdin
    ? execFileSync(formatter, args, {
        input: original,
        stdio: ['pipe', 'pipe', 'inherit'],
        maxBuffer: 16 * 1024 * 1024,
      })
    : execFileSync(formatter, [...args, staged], {
        stdio: ['ignore', 'pipe', 'inherit'],
        maxBuffer: 16 * 1024 * 1024,
      })
  if (formatted.equals(original)) return
  // Let Git account for line endings and unstaged file mode changes.
  if (git(['--literal-pathspecs', 'diff', '--name-only', '-z', '--', file])) {
    throw Error(`部分暂存的 ${file} 需要格式化。请先运行 ${fixHint}，再暂存要提交的改动。`)
  }
  writeFileSync(file, formatted)
  writeFileSync(staged, formatted)
  git(['--literal-pathspecs', 'add', '--', file])
  console.log(formatter, file)
}

function check() {
  // Treat renames as deletion + addition so moving a file out of a subsystem also runs its checks.
  const changed = new Set(git(['diff', '--cached', '--no-renames', '--name-only', '-z']).split('\0').filter(Boolean))
  const viewer = [...changed].some(file => file.startsWith('viewer/') && !file.endsWith('.md'))
  const goChanged = [...changed].some(file => file.endsWith('.go') || file === 'go.mod' || file === 'go.sum')
  const goStaged = git(['ls-files', '-z', '--', '*.go']).split('\0').filter(file => file && changed.has(file))
  const protoChanged = [...changed].some(file => file.startsWith('proto/'))
  const rustChanged = [...changed].some(file => (file.startsWith('hostd/') && !file.endsWith('.md')) || file.startsWith('proto/'))
  const rustStaged = git(['ls-files', '-z', '--', 'hostd/*.rs', 'hostd/**/*.rs'])
    .split('\0')
    .filter(file => file && changed.has(file))
  const scriptsChanged = [...changed].some(
    file => (file.startsWith('scripts/') && /\.(?:js|cjs|mjs)$/.test(file)) || file.startsWith('.githooks/'),
  )
  const scriptsStaged = [...changed].filter(file => file.startsWith('scripts/') && /\.(?:js|cjs|mjs)$/.test(file))

  if (!goChanged && !viewer && !rustChanged && !protoChanged && !scriptsChanged) return

  const dir = mkdtempSync(join(tmpdir(), 'wuwei-commit-'))
  try {
    // Check the staged index snapshot without stashing local unstaged edits.
    let paths = ''
    if (goChanged) {
      paths += git(['ls-files', '-z', '--', 'go.mod', 'go.sum', 'main.go', 'cmd/', 'internal/'])
    }
    if (viewer) {
      paths += git(['ls-files', '-z', '--', 'viewer/'])
    }
    if (goChanged || viewer) {
      paths += git(['ls-files', '-z', '--', 'examples/'])
    }
    if (rustChanged || protoChanged) {
      paths += git(['ls-files', '-z', '--', 'hostd/', 'proto/'])
    }
    if (scriptsChanged) {
      paths += git(['ls-files', '-z', '--', 'scripts/', '.githooks/'])
    }
    if (paths) {
      git(['checkout-index', '--prefix=' + dir.replaceAll('\\', '/') + '/', '-z', '--stdin'], paths)
    }

    // 1. Go format, vet & tests
    if (goChanged) {
      for (const file of goStaged) {
        formatStagedFile(dir, file, 'gofmt', [], false, 'just fmt')
      }
      execFileSync('go', ['vet', './...'], {cwd: dir, stdio: 'inherit'})
      execFileSync('go', ['test', './...'], {cwd: dir, stdio: 'inherit'})
    }

    // 2. Protobuf lint
    if (protoChanged && existsSync(join(dir, 'proto', 'buf.yaml'))) {
      if (hasCommand('buf')) {
        execFileSync('buf', ['lint'], {cwd: join(dir, 'proto'), stdio: 'inherit'})
      } else {
        console.warn('pre-commit: buf not found on PATH; skipping proto buf lint')
      }
    }

    // 3. Rust format, clippy (-D warnings) & tests
    if (rustChanged && existsSync(join(dir, 'hostd', 'Cargo.toml'))) {
      for (const file of rustStaged) {
        formatStagedFile(dir, file, 'rustfmt', ['--edition', '2024'], true, 'just fmt-rust')
      }
      const rustEnv = {
        ...process.env,
        CARGO_TARGET_DIR: process.env.CARGO_TARGET_DIR || resolve('hostd/target'),
      }
      const manifest = join(dir, 'hostd', 'Cargo.toml')
      execFileSync('cargo', ['fmt', '--manifest-path', manifest, '--all', '--', '--check'], {
        cwd: dir,
        env: rustEnv,
        stdio: 'inherit',
      })
      execFileSync(
        'cargo',
        ['clippy', '--manifest-path', manifest, '--no-default-features', '--all-targets', '--', '-D', 'warnings'],
        {cwd: dir, env: rustEnv, stdio: 'inherit'},
      )
      execFileSync(
        'cargo',
        ['test', '--manifest-path', manifest, '--no-default-features'],
        {cwd: dir, env: rustEnv, stdio: 'inherit'},
      )
    }

    // 4. Viewer (TypeScript / JS / CSS) lint & tests (npm test runs pretest -> lint)
    if (viewer && existsSync(join(dir, 'viewer', 'package.json'))) {
      const cwd = join(dir, 'viewer')
      symlinkSync(resolve('viewer/node_modules'), join(cwd, 'node_modules'), 'junction')
      execFileSync('just', ['--justfile', resolve('justfile'), '--working-directory', dir, 'test-viewer'], {
        stdio: 'inherit',
      })
    }

    // 5. Repo JS scripts syntax check & hook unit tests
    if (scriptsChanged) {
      for (const file of scriptsStaged) {
        const staged = join(dir, file)
        if (existsSync(staged) && lstatSync(staged).isFile()) {
          execFileSync('node', ['--check', staged], {cwd: dir, stdio: 'inherit'})
        }
      }
      const hookTest = join(dir, 'scripts', 'hooks.test.mjs')
      if (existsSync(hookTest)) {
        execFileSync('node', ['--test', hookTest], {cwd: dir, stdio: 'inherit'})
      }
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

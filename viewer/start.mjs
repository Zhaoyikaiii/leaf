// One foreground process owns this preview. A failure on either port stops it.
import {spawn} from 'node:child_process'
import {resolve} from 'node:path'
import {context} from 'esbuild'

const host = '127.0.0.1'
const port = Number(process.env.LEAF_VIEWER_PORT || 5173)
const apiPort = Number(process.env.LEAF_PORT || 4318)
if (![port, apiPort].every((n) => Number.isInteger(n) && n >= 1 && n <= 65535) || port === apiPort) {
  throw Error('请为 LEAF_PORT 和 LEAF_VIEWER_PORT 指定两个不同的有效端口')
}
const origin = 'http://' + host + ':' + port
const cwd = process.env.INIT_CWD || process.cwd()
const envBin = process.env.LEAF_BIN
const bin = envBin
  ? /[/\\]/.test(envBin)
    ? resolve(cwd, envBin)
    : envBin
  : resolve('../bin', process.platform === 'win32' ? 'leaf.exe' : 'leaf')
const args = ['-port', String(apiPort), '-viewer-origin', origin]
if (process.argv[2]) args.push('-root', resolve(cwd, process.argv[2]))
if (process.env.LEAF_DATA) args.push('-data', resolve(cwd, process.env.LEAF_DATA))

process.env.LEAF_API_ORIGIN = 'http://' + host + ':' + apiPort
await import('./build.mjs')
const viewer = await context({write: false})
try {
  await viewer.serve({host, port, servedir: 'dist'})
  const leaf = spawn(bin, args, {cwd, stdio: 'inherit'})
  const stop = () => {
    if (!leaf.killed) leaf.kill('SIGTERM')
  }
  process.once('SIGTERM', stop)
  process.once('SIGINT', stop)
  leaf.on('error', (error) => console.error('启动 Leaf 失败', error.message))
  leaf.on('spawn', () => console.log('Leaf Viewer  ' + origin))
  const code = await new Promise((resolve) => leaf.once('close', resolve))
  process.exitCode = code ?? 0
} finally {
  await viewer.dispose()
}

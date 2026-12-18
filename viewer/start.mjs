import {spawn} from 'node:child_process'
import {resolve} from 'node:path'
import {context} from 'esbuild'

const host = '127.0.0.1'
const port = Number(process.env.WUWEI_VIEWER_PORT || 5173), apiPort = Number(process.env.WUWEI_PORT || 4318)
if (![port, apiPort].every((n) => Number.isInteger(n) && n >= 1 && n <= 65535) || port === apiPort)
  throw Error('请为 WUWEI_PORT 和 WUWEI_VIEWER_PORT 指定两个不同的有效端口')
const origin = `http://${host}:${port}`, cwd = process.env.INIT_CWD || process.cwd(), envBin = process.env.WUWEI_BIN
const bin = envBin ? (/[/\\]/.test(envBin) ? resolve(cwd, envBin) : envBin) : resolve('../bin', process.platform === 'win32' ? 'wuwei.exe' : 'wuwei')
const args = ['-port', String(apiPort), '-viewer-origin', origin]
if (process.argv[2]) args.push('-root', resolve(cwd, process.argv[2]))
if (process.env.WUWEI_DATA) args.push('-data', resolve(cwd, process.env.WUWEI_DATA))

process.env.WUWEI_API_ORIGIN = `http://${host}:${apiPort}`
await import('./build.mjs')
const viewer = await context({write: false})
try {
  await viewer.serve({host, port, servedir: 'dist'})
  const wuwei = spawn(bin, args, {cwd, stdio: 'inherit'})
  const stop = () => { if (!wuwei.killed) wuwei.kill('SIGTERM') }
  process.once('SIGTERM', stop); process.once('SIGINT', stop)
  wuwei.on('error', (error) => console.error('启动 Wuwei 失败', error.message))
  wuwei.on('spawn', () => console.log('Wuwei Viewer  ' + origin))
  process.exitCode = (await new Promise((res) => wuwei.once('close', res))) ?? 0
} finally {
  await viewer.dispose()
}

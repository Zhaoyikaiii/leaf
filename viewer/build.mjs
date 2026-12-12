import {build} from 'esbuild'
import {readFileSync, readdirSync, writeFileSync} from 'node:fs'
import {join} from 'node:path'
import {copyFile, mkdir} from 'node:fs/promises'

// Keep the running Web preview independent of a simultaneous desktop build.
const desktop = process.argv.includes('--desktop')
const dist = desktop ? 'dist-desktop' : 'dist'
const assets = join(dist, 'assets')
await mkdir(assets, {recursive: true})
const result = await build({
  entryPoints: {app: 'src/index.tsx', globalLayout: 'src/globalLayout.worker.ts'},
  outdir: assets,
  bundle: true,
  splitting: true,
  loader: {'.woff': 'file', '.woff2': 'file', '.ttf': 'file'},
  minify: true,
  format: 'esm',
  target: 'es2022',
  define: {
    'process.env.NODE_ENV': '"production"',
    LEAF_API_ORIGIN: JSON.stringify(
      desktop ? '' : (process.env.LEAF_API_ORIGIN?.replace(/\/$/, '') ?? 'http://127.0.0.1:4317')
    ),
  },
  metafile: true,
  legalComments: 'linked',
  logLevel: 'info',
})
await Promise.all([copyFile('index.html', join(dist, 'index.html')), copyFile('leaf.svg', join(assets, 'leaf.svg'))])

// Keep the license text for every package that contributed code to a bundle.
const packages = new Set()
for (const output of Object.values(result.metafile.outputs)) {
  for (const [file, input] of Object.entries(output.inputs)) {
    if (!input.bytesInOutput || !file.includes('node_modules/')) continue
    const parts = file.split('/')
    const i = parts.lastIndexOf('node_modules')
    packages.add(parts.slice(0, i + (parts[i + 1].startsWith('@') ? 3 : 2)).join('/'))
  }
}
const sections = [...packages]
  .map((dir) => {
    const {name, version} = JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8'))
    const files = readdirSync(dir)
      .filter((f) => /^(licen[cs]e|notice|copying)(\.|$)/i.test(f))
      .sort()
    if (!files.length) throw new Error('Missing license for ' + name)
    return name + '@' + version + '\n\n' + files.map((f) => readFileSync(join(dir, f), 'utf8').trimEnd()).join('\n\n')
  })
  .sort()
writeFileSync(
  join(assets, 'THIRD-PARTY-LICENSES.txt'),
  'Third-party licenses for Leaf Local Web\n\n' + sections.join('\n\n' + '='.repeat(72) + '\n\n') + '\n'
)

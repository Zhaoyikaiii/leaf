import {build} from 'esbuild'
import {existsSync,mkdirSync,readFileSync,readdirSync,writeFileSync} from 'node:fs'
import {dirname,join,resolve} from 'node:path'
import {copyFile,mkdir} from 'node:fs/promises'

await mkdir('dist/assets',{recursive:true})
const result=await build({
  entryPoints: {app:'src/index.tsx',globalLayout:'src/globalLayout.worker.ts'},
  outdir:'dist/assets', bundle:true, minify:true, format:'esm', target:'es2022',
  define:{
    'process.env.NODE_ENV':'"production"',
    LEAF_API_ORIGIN:JSON.stringify(process.env.LEAF_API_ORIGIN?.replace(/\/$/, '') ?? 'http://127.0.0.1:4317')
  },
  metafile:true,legalComments:'linked',logLevel:'info'
})
await Promise.all([copyFile('index.html','dist/index.html'),copyFile('leaf.svg','dist/assets/leaf.svg')])

// These distributions inline dependency sources into a single input file.
// html2canvas's map calls several of them "node_modules/src"; its manifest
// and nested maps identify the css-line-break / text-segmentation chains.
const embeddedIn = {
  'html2canvas': ['css-line-break', 'text-segmentation', 'utrie', 'base64-arraybuffer'],
  '@antv/g-lite': ['d3-color']
}

function installedPackage(from, name) {
  for (let dir = resolve(from); ; dir = dirname(dir)) {
    const candidate = join(dir, 'node_modules', name)
    if (existsSync(join(candidate, 'package.json'))) return candidate
    if (dir === dirname(dir)) throw new Error('Missing installed license source for ' + name)
  }
}

const packages = new Map()
function include(dir, parent) {
  dir = resolve(dir)
  if (!packages.has(dir)) {
    packages.set(dir, { manifest: JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8')), embedded: new Set() })
  }
  if (parent) packages.get(dir).embedded.add(parent)
}

const inputs = new Set(Object.values(result.metafile.outputs).flatMap(out =>
  Object.keys(out.inputs).filter(file => out.inputs[file].bytesInOutput > 0)))
for (const file of inputs) {
  const parts = file.split('/')
  const i = parts.lastIndexOf('node_modules')
  if (i < 0) continue
  const end = i + (parts[i + 1].startsWith('@') ? 3 : 2)
  const root = parts.slice(0, end).join('/')
  if (existsSync(join(root, 'package.json'))) include(root)
  else {
    // @antv/layout publishes transformed copies under lib/node_modules,
    // without their manifests. Resolve the corresponding installed package.
    let owner = dirname(root)
    while (!existsSync(join(owner, 'package.json')) && owner !== dirname(owner)) owner = dirname(owner)
    const parent = JSON.parse(readFileSync(join(owner, 'package.json'), 'utf8')).name
    include(installedPackage(owner, parts.slice(i + 1, end).join('/')), parent)
  }
}
for (const [dir, { manifest }] of packages) {
  for (const name of embeddedIn[manifest.name] ?? []) include(installedPackage(dir, name), manifest.name)
}

// Four AntV npm releases omit a license file. Include their declared terms
// and published attribution without borrowing another package's copyright.
const missingFiles = new Set(['@antv/algorithm@0.1.26', '@antv/util@2.0.17', '@antv/event-emitter@0.1.3', '@antv/g-lite@2.7.3'])
const termsFrom = { MIT: ['@antv/g', 'LICENSE'], ISC: ['d3-hierarchy', 'LICENSE'] }
function notices(dir, manifest) {
  const files = readdirSync(dir, { withFileTypes: true }).filter(entry => entry.isFile() &&
    /^(?:licen[cs]es?|copying|notice|copyright(?:notice)?|third[-_ ]party[-_ ](?:notices|licenses))(?:$|[._ -])/i.test(entry.name))
    .map(entry => entry.name).sort()
  if (files.length) return files.map(name => name + '\n\n' + readFileSync(join(dir, name), 'utf8').trimEnd()).join('\n\n')
  const id = manifest.name + '@' + manifest.version
  if (!missingFiles.has(id)) throw new Error('Inspect missing license file for ' + id)
  const [pkg, file] = termsFrom[manifest.license]
  const reference = readFileSync(join(installedPackage('.', pkg), file), 'utf8')
  const terms = reference.slice(reference.indexOf('Permission ')).trimEnd()
  if (!terms.startsWith('Permission ')) throw new Error('Cannot locate ' + manifest.license + ' terms')
  return ['No license file in this npm distribution.', 'Declared license: ' + manifest.license,
    manifest.author && 'Published author: ' + (manifest.author.name || manifest.author),
    'Repository: ' + (manifest.repository.url || manifest.repository), '', terms].filter(line => line !== undefined).join('\n')
}

const sections = [...packages].map(([dir, { manifest, embedded }]) => {
  const id = manifest.name + '@' + manifest.version
  const origin = embedded.size ? '\nInstalled license source for copies embedded in: ' + [...embedded].sort().join(', ') : ''
  return id + origin + '\n\n' + notices(dir, manifest)
}).sort()
mkdirSync('dist/assets', { recursive: true })
writeFileSync('dist/assets/THIRD-PARTY-LICENSES.txt', 'Third-party licenses for Leaf Local Web\n\n' +
  sections.join('\n\n' + '='.repeat(72) + '\n\n') + '\n')

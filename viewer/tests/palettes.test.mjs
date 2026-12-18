import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import test from 'node:test'
import {palettes, parsePalette} from '../src/palettes.ts'
import {nodeColor, nodeColorIndex, nodeColors, typeColor} from '../src/globalTypes.ts'

test('only known palette IDs are restored from local preferences', () => {
  for (const id of Object.keys(palettes)) assert.equal(parsePalette(id), id)
  for (const id of [undefined, '', 'system', 'dark', 'removed', '__proto__', 'constructor']) {
    assert.equal(parsePalette(id), 'silver35')
  }
})

test('sidebar markers and cached graph nodes use the same theme color slots', () => {
  const css = readFileSync(new URL('../src/style.css', import.meta.url), 'utf8')
  for (const name of nodeColors) assert.ok(css.includes('@property ' + name + '{'), name)
  for (const [path, node_type, key] of [['index.md', 'note', 'note'], ['docs/a.md', 'note', 'docs'], ['docs/b.md', 'task', 'task']]) {
    const node = {path, node_type}
    assert.equal(nodeColor(node), typeColor(key))
    assert.equal(nodeColor(node), `var(${nodeColors[nodeColorIndex(node)]})`)
  }
})

test('Silver 35 keeps distinct chromatic node colors on both canvas backgrounds', () => {
  const css = readFileSync(new URL('../src/style.css', import.meta.url), 'utf8')
  const silver = css.match(/\[data-palette=silver35\]\s*\{([^}]+)\}/)[1]
  const tokens = [...silver.matchAll(/(--[\w-]+):\s*light-dark\(\s*(#\w+),\s*(#\w+)\s*\)/g)]
  for (const index of [2, 3]) {
    const colors = Object.fromEntries(tokens.map(token => [token[1], token[index]]))
    const bg = luminance(colors['--graph'])
    const nodes = nodeColors.map(name => colors[name])
    assert.equal(new Set(nodes).size, nodeColors.length)
    for (const hex of nodes) {
      const rgb = hex.slice(1).match(/../g).map(pair => parseInt(pair, 16))
      assert.ok(Math.max(...rgb) - Math.min(...rgb) >= 48, `${hex} is too close to gray`)
      const fg = luminance(hex)
      assert.ok((Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05) >= 3, hex)
    }
  }
})

// Relative luminance for the sRGB hex colors in the palette definitions.
function luminance(hex) {
  const rgb = hex.slice(1).match(hex.length === 4 ? /./g : /../g).map(pair => {
    const channel = parseInt(pair.length === 1 ? pair.repeat(2) : pair, 16) / 255
    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4
  })
  return rgb[0] * 0.2126 + rgb[1] * 0.7152 + rgb[2] * 0.0722
}

test('every palette defines readable foregrounds for light and dark surfaces', () => {
  const css = readFileSync(new URL('../src/style.css', import.meta.url), 'utf8')
  for (const id of Object.keys(palettes)) {
    const block = css.match(new RegExp('\\[data-palette=' + id + '\\]\\s*\\{([^}]+)\\}'))?.[1]
    assert.ok(block, id)
    const tokens = [...block.matchAll(/--(\w+):\s*light-dark\(\s*(#\w+),\s*(#\w+)\s*\)/g)]
    for (const [mode, index] of [['light', 2], ['dark', 3]]) {
      const colors = Object.fromEntries(tokens.map(token => [token[1], luminance(token[index])]))
      for (const bg of ['paper', 'sidebar', 'raised', 'graph']) {
        const foregrounds = bg === 'graph' ? ['text'] : ['ink', 'text', 'muted', 'faint', 'accent', 'keyword', 'string', 'number']
        for (const fg of foregrounds) {
          const ratio = (Math.max(colors[fg], colors[bg]) + 0.05) / (Math.min(colors[fg], colors[bg]) + 0.05)
          assert.ok(ratio >= 4.5, `${id} ${mode} ${fg} on ${bg} has contrast ${ratio}`)
        }
      }
    }
  }
})

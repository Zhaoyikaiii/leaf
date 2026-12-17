import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import test from 'node:test'
import {palettes, parsePalette} from '../src/palettes.ts'

test('only known palette IDs are restored from local preferences', () => {
  for (const id of Object.keys(palettes)) assert.equal(parsePalette(id), id)
  for (const id of [undefined, '', 'system', 'dark', 'removed', '__proto__', 'constructor']) {
    assert.equal(parsePalette(id), 'leaf')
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

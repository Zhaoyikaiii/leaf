import assert from 'node:assert/strict'
import test from 'node:test'
import {build} from 'esbuild'

// Render the same Markdown through the real viewer in both runtime modes.
async function reader(desktop) {
  const {outputFiles} = await build({
    stdin: {
      contents: `
        import {renderToStaticMarkup} from 'react-dom/server.edge'
        import {Reading} from './src/Reading'
        export const render = doc => renderToStaticMarkup(<Reading doc={doc} open={() => {}} />)
      `,
      resolveDir: process.cwd(),
      loader: 'tsx',
    },
    jsx: 'automatic',
    define: {'globalThis.mygo': desktop ? '{}' : 'undefined', 'process.env.NODE_ENV': '"production"'},
    format: 'esm',
    bundle: true,
    write: false,
  })
  const module = await import('data:text/javascript;base64,' + Buffer.from(outputFiles[0].contents).toString('base64'))
  return module.render
}

const desktop = await reader(true)
const web = await reader(false)

test('a GitHub link keeps its query and fragment and identifies the browser destination', () => {
  const doc = {content: '[Sip 主分支](https://github.com/example/sip/commit/56bb799?a=1&b=2#diff)'}
  for (const [render, action] of [
    [desktop, '在默认浏览器中打开'],
    [web, '在新标签页中打开'],
  ]) {
    const html = render(doc)
    assert.match(html, /href="https:\/\/github\.com\/example\/sip\/commit\/56bb799\?a=1&amp;b=2#diff"/)
    assert.match(html, /target="_blank" rel="noopener noreferrer"/)
    assert.ok(html.includes('aria-description="' + action + ' · github.com"'))
    assert.match(html, /Sip 主分支<\/span><svg .*aria-hidden="true"/)
    assert.doesNotMatch(html, /<button/)
  }
})

test('resolved wiki and Markdown links stay in the canvas, and local headings stay in the card', () => {
  const html = desktop({
    path: 'A.md',
    content: '[[B|入口]] [看板](Board.md) [本节](#标题)',
    headings: [{text: '标题', line: 2}],
    links: [
      {kind: 'wikilink', raw: 'B', status: 'resolved', target: 'B.md'},
      {kind: 'markdown', raw: 'Board.md', status: 'resolved', target: 'Tasks/Board.md'},
      {kind: 'markdown', raw: '#标题', status: 'resolved', target: 'A.md', targetLine: 2, fragment: '标题'},
    ],
  })
  assert.equal(html.match(/<button /g)?.length, 3)
  assert.match(html, /在画布中打开 · B.md/)
  assert.match(html, /在画布中打开 · Board.md/)
  assert.match(html, /跳至本文 · 标题/)
  assert.doesNotMatch(html, /<a |<svg/)
})

test('only valid HTTP(S) addresses become external links, including bare URLs', () => {
  const html = desktop({
    content: '[bad](https://) [local](file:///tmp/note.md) [code](javascript:alert(1)) http://localhost:4318/doc',
  })
  assert.equal(html.match(/<a /g)?.length, 1)
  assert.match(html, /在默认浏览器中打开 · localhost:4318/)
})

test('extended Markdown renders math, callouts, literal code and tag controls', () => {
  const html = web({
    path: 'A.md',
    content: '> [!warning]- 注意\n> #主题\n\n$e^{i\\pi}$\n\n```js\nconst x = "<img src=x>";\n```\n\n- [x] 已完成',
  })
  assert.match(html, /data-kind="warning"/)
  assert.match(html, /<summary>注意<\/summary>/)
  assert.match(html, /reading-tag/)
  assert.match(html, /katex-mathml/)
  assert.match(html, /hljs-keyword/)
  assert.doesNotMatch(html, /<img src=x>/)
  assert.equal(html.match(/type="checkbox"/g).length, 1)
  assert.doesNotMatch(html, /\[x\]/)
})

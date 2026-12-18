import assert from 'node:assert/strict'
import test from 'node:test'
import {build} from 'esbuild'

// Render the same Markdown through the real viewer in both runtime modes.
async function reader(desktop) {
  const {outputFiles} = await build({
    stdin: {
      contents: `
        import {renderToStaticMarkup} from 'react-dom/server.edge'
        import {Desk} from './src/desk'
        import {Reading} from './src/Reading'
        export {default as React} from 'react'
        export {Library} from './src/mygo'
        export const render = (doc, desk = null) => renderToStaticMarkup(<Desk value={desk}><Reading doc={doc} open={() => {}} /></Desk>)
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
  return import('data:text/javascript;base64,' + Buffer.from(outputFiles[0].contents).toString('base64'))
}

const {render: desktop, React, Library} = await reader(true)
const {render: web} = await reader(false)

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

test('local PDFs stay as text while only images reach readAsset', t => {
  // 静态渲染不会执行 effect，用 useMemo 同步触发读取，并让桌面接口立即返回图片。
  t.mock.method(React, 'useEffect', React.useMemo)
  const reads = []
  t.mock.method(Library.readAsset, 'with', () => (_root, _origin, target, wiki) => {
    reads.push([target, wiki])
    return {then: resolve => Promise.resolve(resolve('data:image/png;base64,AA=='))}
  })

  // PDF 保留显示名，空标签回退到目标路径；远程 PDF 仍交给浏览器。
  for (const [content, expectedReads, markup] of [
    ['![封面](cover.png)', [['cover.png', false]], /<img .*alt="封面"/],
    ['![[photo.JPG|320]]', [['photo.JPG', true]], /<img .*width="320"/],
    ['[照片](scan.jpeg)', [['scan.jpeg', false]], /<img .*alt="scan\.jpeg"/],
    ['![](banner.webp?v=2)', [['banner.webp?v=2', false]], /<img .*loading="lazy"/],
    ['![[loop.gif]]', [['loop.gif', true]], /<img .*alt="loop\.gif"/],
    ['[手册](guide.pdf)', [], /<span class="unresolved-link" title="暂不支持预览 PDF · guide\.pdf"><span>手册</],
    ['![[book.PDF#page=3|第三页]]', [], />第三页</],
    ['![插图](figure.pdf?v=2)', [], />插图</],
    ['![[paper.pdf]]', [], />paper\.pdf</],
    ['[](docs/empty.pdf)', [], />docs\/empty\.pdf</],
    ['[在线](https://example.org/file.pdf)', [], /<a href="https:\/\/example\.org\/file\.pdf"/],
  ]) {
    reads.length = 0
    const html = desktop({path: 'A.md', content}, {root: '/vault', revision: 1})
    assert.deepEqual(reads, expectedReads, content)
    assert.doesNotMatch(html, /<object\b/)
    assert.match(html, markup)
    if (expectedReads.length) assert.match(html, /<img .*src="data:image\/png;base64,AA=="/)
    else assert.doesNotMatch(html, /<img\b/)
  }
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

import assert from 'node:assert/strict'
import test from 'node:test'
import {frontmatter, updateField, wikiPath, resolveWiki, suggestions, section} from '../src/vault.ts'
import {lex, taskOffsets, blockSpans} from '../src/markdown.ts'

test('editing typed YAML preserves comments, nested data, CRLF, BOM and prose', () => {
  const body = '# 标题\r\n\r\n---\r\nother\r\n'
  const original = '\uFEFF---\r\n# keep\r\nstatus: open\r\nextra: {nested: 42}\r\n---\r\n' + body
  const next = updateField(updateField(original, 'status', 'done'), 'published', true)
  assert.ok(next.startsWith('\uFEFF---\r\n'))
  assert.match(next, /# keep/)
  assert.doesNotMatch(next, /(?<!\r)\n/)
  assert.equal(frontmatter(next).body, body)
  assert.match(next, /status: done/)
  assert.match(next, /published: true/)
  assert.match(next, /nested: 42/)
  assert.equal(frontmatter(updateField('# Note', 'tags', ['A', 'B'])).body, '# Note')
  assert.throws(() => updateField('---\nkey: [open\n---\nBody', 'key', 1))
  assert.throws(() => updateField('---\nkey: open\nBody', 'key', 1))
})

test('fuzzy wiki completion and relative creation never guess an ambiguous path', () => {
  const nodes = [
    {path: 'a/sub/X.md', title: 'A short title'},
    {path: 'b/sub/X.md', title: 'B'},
  ]
  const aliases = {'a/sub/X.md': ['小星星'], 'b/sub/X.md': ['旧名字']}
  assert.equal(resolveWiki('sub/X', 'A.md', nodes, aliases), null)
  assert.equal(resolveWiki('X', 'A.md', nodes, aliases), null)
  assert.equal(resolveWiki('小星星#heading', 'A.md', nodes, aliases), 'a/sub/X.md')
  assert.equal(resolveWiki('../b/sub/X', 'a/New.md', nodes, aliases), 'b/sub/X.md')
  assert.equal(wikiPath('../../outside', 'a/New.md'), '')
  assert.equal(wikiPath('./new#heading|name', 'a/New.md'), 'a/new.md')
  assert.equal(wikiPath('https://example.com', 'a/New.md'), '')
  for (const term of ['a sh', 'a/s', '小星']) assert.equal(suggestions(term, nodes, aliases)[0].path, 'a/sub/X.md')
})

test('only real task boxes map to source offsets even with nested lists, duplicate tasks and CRLF', () => {
  const source = ['```md', '- [ ] abc', '```', '', '- [ ] abc', '  - [x] nested', '- [ ] abc', ''].join('\r\n')
  const positions = taskOffsets(source, lex(source))
  assert.deepEqual(positions, [
    source.indexOf('- [ ] abc', 12) + 3,
    source.indexOf('[x]') + 1,
    source.lastIndexOf('[ ]') + 1,
  ])
})

test('embedding a heading stops at its next sibling and preserves subsections', () => {
  const content = '# A\n## Block\ntext\n### Sub\nmore\n## Next\nstop'
  const headings = [
    {line: 1, level: 1},
    {line: 2, level: 2},
    {line: 4, level: 3},
    {line: 6, level: 2},
  ]
  assert.equal(section(content, headings, 2), '## Block\ntext\n### Sub\nmore')
  assert.equal(section(content, headings, 5), '')
})

test('inline source spans preserve frontmatter, CRLF and repeated blocks', () => {
  const body = 'Same\r\n\r\nSame\r\n\r\n- item\r\n- item\r\n'
  const content = '---\r\ntags: [a]\r\n---\r\n' + body
  const tokens = lex(body)
  const spans = blockSpans(content, body, tokens).filter((s) => s && s.end > s.start)
  assert.deepEqual(
    spans.map((s) => s.line),
    [4, 6, 8]
  )
  assert.deepEqual(
    spans.map((s) => content.slice(s.start, s.end)),
    ['Same', 'Same', '- item\r\n- item']
  )
})

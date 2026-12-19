export type FindDirection = 'forward' | 'backward'

export interface TextMatch {
  start: number
  end: number
  line: number
}

/**
 * Neovim smartcase: case-insensitive when query is all lowercase,
 * case-sensitive as soon as query contains an uppercase letter.
 */
export function isCaseSensitiveQuery(query: string): boolean {
  return query !== query.toLowerCase()
}

export function findTextMatches(text: string, query: string): TextMatch[] {
  if (!query) return []
  const caseSensitive = isCaseSensitiveQuery(query)
  const hay = caseSensitive ? text : text.toLowerCase()
  const needle = caseSensitive ? query : query.toLowerCase()
  const matches: TextMatch[] = []
  let line = 1
  let scanFrom = 0
  let pos = 0
  while (pos <= hay.length - needle.length) {
    const idx = hay.indexOf(needle, pos)
    if (idx < 0) break
    for (let i = scanFrom; i < idx; i++) {
      if (text.charCodeAt(i) === 10) line++
    }
    scanFrom = idx
    matches.push({start: idx, end: idx + needle.length, line})
    pos = idx + Math.max(1, needle.length)
  }
  return matches
}

/**
 * Pick the initial match index according to search direction and optional
 * current viewport/cursor anchor.
 * - forward: first match at or after anchor (wrapping to 0)
 * - backward: last match at or before anchor (wrapping to total - 1)
 */
export function initialMatchIndex(
  positions: readonly number[],
  direction: FindDirection,
  anchor?: number,
): number {
  const total = positions.length
  if (!total) return -1
  if (anchor === undefined) return direction === 'forward' ? 0 : total - 1
  if (direction === 'forward') {
    const idx = positions.findIndex(p => p >= anchor)
    return idx >= 0 ? idx : 0
  }
  for (let i = total - 1; i >= 0; i--) {
    if (positions[i] <= anchor) return i
  }
  return total - 1
}

/**
 * Vim-style match stepping:
 * - delta = +1 (`n` / Enter): advances in the search's primary direction
 * - delta = -1 (`N` / Shift+Enter): moves opposite to the search's primary direction
 */
export function stepMatchIndex(
  current: number,
  total: number,
  direction: FindDirection,
  delta: 1 | -1,
): number {
  if (total <= 0) return -1
  const dirStep = direction === 'forward' ? delta : -delta
  const base = current < 0 ? (dirStep > 0 ? -1 : 0) : current
  return (base + dirStep + total) % total
}

export interface DomHighlightMatch {
  mark: HTMLElement
  line: number
}

const SKIP_TAGS = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEXTAREA', 'INPUT', 'SELECT', 'BUTTON', 'SVG'])

export function clearHighlightsInElement(root: HTMLElement | null) {
  if (!root) return
  const marks = root.querySelectorAll('mark.note-find-hit')
  if (!marks.length) return
  const parents = new Set<Node>()
  for (const mark of marks) {
    const parent = mark.parentNode
    if (!parent) continue
    parents.add(parent)
    parent.replaceChild(document.createTextNode(mark.textContent || ''), mark)
  }
  for (const p of parents) p.normalize()
}

export function highlightMatchesInElement(root: HTMLElement | null, query: string): DomHighlightMatch[] {
  clearHighlightsInElement(root)
  if (!root || !query) return []

  const caseSensitive = isCaseSensitiveQuery(query)
  const needle = caseSensitive ? query : query.toLowerCase()
  const needleLen = needle.length
  const textNodes: Text[] = []
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement
      if (!parent || !node.nodeValue) return NodeFilter.FILTER_REJECT
      if (SKIP_TAGS.has(parent.tagName)) return NodeFilter.FILTER_REJECT
      if (parent.closest('.katex, .formula, .note-outline-inline, .inline-append, .note-find-bar')) {
        return NodeFilter.FILTER_REJECT
      }
      return NodeFilter.FILTER_ACCEPT
    },
  })
  let cur: Node | null
  while ((cur = walker.nextNode())) textNodes.push(cur as Text)

  const hits: DomHighlightMatch[] = []
  for (const node of textNodes) {
    const raw = node.nodeValue || ''
    const hay = caseSensitive ? raw : raw.toLowerCase()
    if (!hay.includes(needle)) continue

    const blockEl = node.parentElement?.closest<HTMLElement>('[data-source-line]')
    const baseLine = blockEl ? Number(blockEl.dataset.sourceLine) || 1 : 1
    const frag = document.createDocumentFragment()
    let last = 0
    let idx = hay.indexOf(needle, 0)
    while (idx >= 0) {
      if (idx > last) frag.appendChild(document.createTextNode(raw.slice(last, idx)))
      const mark = document.createElement('mark')
      mark.className = 'note-find-hit'
      mark.textContent = raw.slice(idx, idx + needleLen)
      const extraLines = raw.slice(0, idx).split('\n').length - 1
      hits.push({mark, line: baseLine + extraLines})
      frag.appendChild(mark)
      last = idx + needleLen
      idx = hay.indexOf(needle, last)
    }
    if (last < raw.length) frag.appendChild(document.createTextNode(raw.slice(last)))
    node.parentNode?.replaceChild(frag, node)
  }
  return hits
}

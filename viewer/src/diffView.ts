export interface InlineSegment {
  text: string
  changed: boolean
}

export interface DiffPaneRow {
  kind: 'ctx' | 'del' | 'add' | 'mod' | 'fold'
  lineNum: number | null
  text: string
  blockIndex?: number
  segments?: InlineSegment[]
}

export interface DiffChangeBlock {
  index: number
  kind: 'add' | 'del' | 'mod'
  leftStart: number
  leftEnd: number
  rightStart: number
  rightEnd: number
}

export interface DiffScrollAnchor {
  leftIndex: number
  rightIndex: number
}

export interface SplitDiffModel {
  leftRows: DiffPaneRow[]
  rightRows: DiffPaneRow[]
  blocks: DiffChangeBlock[]
  anchors: DiffScrollAnchor[]
  binaryNote: string
}

export interface ParsedUnifiedLine {
  kind: 'meta' | 'hunk' | 'add' | 'del' | 'ctx'
  oldNum: string
  newNum: string
  text: string
}

export interface BreadcrumbSegment {
  label: string
  /** Relative folder path ending with '/' for folders, full relative path for file, or '' for vault root. */
  path: string
  isRoot: boolean
  isFile: boolean
}

export function buildBreadcrumbSegments(rootName: string, relPath: string, isFolderOnly = false): BreadcrumbSegment[] {
  const root = rootName.trim() || 'Vault'
  const out: BreadcrumbSegment[] = [{label: root, path: '', isRoot: true, isFile: false}]
  const normalized = relPath.replace(/\\/g, '/').replace(/^\/+|\/+$/g, '')
  if (!normalized) return out
  const parts = normalized.split('/').filter(Boolean)
  let prefix = ''
  parts.forEach((part, idx) => {
    const isLast = idx === parts.length - 1
    const isFile = isLast && !isFolderOnly
    prefix = prefix ? `${prefix}/${part}` : part
    out.push({
      label: part,
      path: isFile ? prefix : `${prefix}/`,
      isRoot: false,
      isFile,
    })
  })
  return out
}

export function joinVaultPath(root: string, relPath: string): string {
  const cleanRoot = root.trim().replace(/[\\/]+$/, '')
  const cleanRel = relPath.trim().replace(/\\/g, '/').replace(/^\/+|\/+$/g, '')
  if (!cleanRoot) return cleanRel
  if (!cleanRel) return cleanRoot
  const sep = cleanRoot.includes('\\') && !cleanRoot.includes('/') ? '\\' : '/'
  return `${cleanRoot}${sep}${cleanRel.split('/').join(sep)}`
}

export function computeInlineDiff(
  oldText: string,
  newText: string,
): {oldSegs: InlineSegment[]; newSegs: InlineSegment[]} {
  if (oldText === newText) {
    return {
      oldSegs: [{text: oldText, changed: false}],
      newSegs: [{text: newText, changed: false}],
    }
  }
  const a = Array.from(oldText)
  const b = Array.from(newText)
  let prefix = 0
  const maxPrefix = Math.min(a.length, b.length)
  while (prefix < maxPrefix && a[prefix] === b[prefix]) prefix++

  let suffix = 0
  const maxSuffix = Math.min(a.length - prefix, b.length - prefix)
  while (suffix < maxSuffix && a[a.length - 1 - suffix] === b[b.length - 1 - suffix]) suffix++

  const maxLen = Math.max(a.length, b.length)
  const commonLen = prefix + suffix
  if (maxLen === 0 || commonLen === 0 || commonLen / maxLen < 0.2) {
    return {
      oldSegs: [{text: oldText, changed: false}],
      newSegs: [{text: newText, changed: false}],
    }
  }

  const build = (chars: string[]): InlineSegment[] => {
    const segs: InlineSegment[] = []
    if (prefix > 0) segs.push({text: chars.slice(0, prefix).join(''), changed: false})
    const midEnd = chars.length - suffix
    if (midEnd > prefix) segs.push({text: chars.slice(prefix, midEnd).join(''), changed: true})
    if (suffix > 0) segs.push({text: chars.slice(midEnd).join(''), changed: false})
    return segs
  }

  return {oldSegs: build(a), newSegs: build(b)}
}

export function parseUnifiedDiff(patch: string): ParsedUnifiedLine[] {
  if (!patch) return []
  const lines = patch.replace(/\r\n/g, '\n').split('\n')
  const out: ParsedUnifiedLine[] = []
  let oldLine = 0
  let newLine = 0

  for (const line of lines) {
    if (line.startsWith('@@ ')) {
      const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line)
      if (m) {
        oldLine = Number(m[1])
        newLine = Number(m[2])
      }
      out.push({kind: 'hunk', oldNum: '', newNum: '', text: line})
    } else if (
      line.startsWith('diff --git ') ||
      line.startsWith('index ') ||
      line.startsWith('--- ') ||
      line.startsWith('+++ ') ||
      line.startsWith('new file mode ') ||
      line.startsWith('deleted file mode ') ||
      line.startsWith('rename ')
    ) {
      out.push({kind: 'meta', oldNum: '', newNum: '', text: line})
    } else if (line.startsWith('+')) {
      out.push({kind: 'add', oldNum: '', newNum: String(newLine++), text: line})
    } else if (line.startsWith('-')) {
      out.push({kind: 'del', oldNum: String(oldLine++), newNum: '', text: line})
    } else {
      const isNoNewline = line.startsWith('\\ ')
      out.push({
        kind: isNoNewline ? 'meta' : 'ctx',
        oldNum: isNoNewline || oldLine === 0 ? '' : String(oldLine++),
        newNum: isNoNewline || newLine === 0 ? '' : String(newLine++),
        text: line,
      })
    }
  }
  return out
}

export function parseSplitDiff(patch: string): SplitDiffModel {
  const empty: SplitDiffModel = {leftRows: [], rightRows: [], blocks: [], anchors: [], binaryNote: ''}
  if (!patch) return empty

  const lines = patch.replace(/\r\n/g, '\n').split('\n')
  for (const line of lines) {
    if (line.startsWith('Binary files ') || line.startsWith('Binary file ')) {
      return {...empty, binaryNote: line}
    }
  }

  const leftRows: DiffPaneRow[] = []
  const rightRows: DiffPaneRow[] = []
  const blocks: DiffChangeBlock[] = []
  const anchors: DiffScrollAnchor[] = [{leftIndex: 0, rightIndex: 0}]

  let inHunk = false
  let oldLine = 0
  let newLine = 0
  let sawHunk = false

  let pendingDel: {lineNum: number; text: string}[] = []
  let pendingAdd: {lineNum: number; text: string}[] = []

  const pushAnchor = () => {
    const li = leftRows.length
    const ri = rightRows.length
    const prev = anchors[anchors.length - 1]
    if (!prev || prev.leftIndex !== li || prev.rightIndex !== ri) {
      anchors.push({leftIndex: li, rightIndex: ri})
    }
  }

  const flushPending = () => {
    if (!pendingDel.length && !pendingAdd.length) return
    pushAnchor()
    const blockIndex = blocks.length
    const leftStart = leftRows.length
    const rightStart = rightRows.length
    const kind: DiffChangeBlock['kind'] =
      pendingDel.length && pendingAdd.length ? 'mod' : pendingAdd.length ? 'add' : 'del'

    const pairCount = kind === 'mod' ? Math.min(pendingDel.length, pendingAdd.length) : 0
    const oldSegList: (InlineSegment[] | undefined)[] = new Array(pendingDel.length)
    const newSegList: (InlineSegment[] | undefined)[] = new Array(pendingAdd.length)
    for (let i = 0; i < pairCount; i++) {
      const inline = computeInlineDiff(pendingDel[i].text, pendingAdd[i].text)
      oldSegList[i] = inline.oldSegs
      newSegList[i] = inline.newSegs
    }

    pendingDel.forEach((d, i) => {
      leftRows.push({
        kind: kind === 'mod' ? 'mod' : 'del',
        lineNum: d.lineNum,
        text: d.text,
        blockIndex,
        segments: oldSegList[i],
      })
    })
    pendingAdd.forEach((a, i) => {
      rightRows.push({
        kind: kind === 'mod' ? 'mod' : 'add',
        lineNum: a.lineNum,
        text: a.text,
        blockIndex,
        segments: newSegList[i],
      })
    })

    blocks.push({
      index: blockIndex,
      kind,
      leftStart,
      leftEnd: leftRows.length,
      rightStart,
      rightEnd: rightRows.length,
    })
    pendingDel = []
    pendingAdd = []
    pushAnchor()
  }

  for (const line of lines) {
    if (line.startsWith('@@ ')) {
      flushPending()
      const m = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@(.*)$/.exec(line)
      if (m) {
        const nextOld = Number(m[1])
        const nextNew = Number(m[3])
        const heading = m[5]?.trim() || ''
        if (sawHunk) {
          const skipped = Math.max(0, nextOld - oldLine, nextNew - newLine)
          const label = skipped > 0
            ? (heading ? `··· ${skipped} · ${heading} ···` : `··· ${skipped} ···`)
            : (heading ? `··· ${heading} ···` : '···')
          leftRows.push({kind: 'fold', lineNum: null, text: label})
          rightRows.push({kind: 'fold', lineNum: null, text: label})
          pushAnchor()
        } else if (nextOld > 1 || nextNew > 1) {
          const skipped = Math.max(nextOld - 1, nextNew - 1)
          const label = heading ? `··· ${skipped} · ${heading} ···` : `··· ${skipped} ···`
          leftRows.push({kind: 'fold', lineNum: null, text: label})
          rightRows.push({kind: 'fold', lineNum: null, text: label})
          pushAnchor()
        }
        oldLine = nextOld
        newLine = nextNew
        inHunk = true
        sawHunk = true
      }
      continue
    }

    if (!inHunk) continue
    if (line.startsWith('\\ ')) continue
    if (line.startsWith('... (truncated)')) {
      flushPending()
      leftRows.push({kind: 'fold', lineNum: null, text: line})
      rightRows.push({kind: 'fold', lineNum: null, text: line})
      pushAnchor()
      continue
    }

    if (line.startsWith('-')) {
      pendingDel.push({lineNum: oldLine++, text: line.slice(1)})
    } else if (line.startsWith('+')) {
      pendingAdd.push({lineNum: newLine++, text: line.slice(1)})
    } else if (line.startsWith(' ') || line === '') {
      flushPending()
      // Ignore trailing empty line produced by splitting a newline-terminated patch at EOF.
      if (line === '' && oldLine === 0 && newLine === 0) continue
      const content = line.startsWith(' ') ? line.slice(1) : ''
      if (line === '') continue
      leftRows.push({kind: 'ctx', lineNum: oldLine++, text: content})
      rightRows.push({kind: 'ctx', lineNum: newLine++, text: content})
    }
  }

  flushPending()
  pushAnchor()

  return {leftRows, rightRows, blocks, anchors, binaryNote: ''}
}

export interface YAnchor {
  leftY: number
  rightY: number
}

/**
 * Piecewise-linearly maps a vertical position from one pane to the corresponding position
 * in the opposite pane using measured block anchor coordinates.
 */
export function mapPiecewiseY(y: number, anchors: readonly YAnchor[], direction: 'leftToRight' | 'rightToLeft'): number {
  if (!anchors.length) return y
  const src = (a: YAnchor) => (direction === 'leftToRight' ? a.leftY : a.rightY)
  const dst = (a: YAnchor) => (direction === 'leftToRight' ? a.rightY : a.leftY)

  if (y <= src(anchors[0])) return dst(anchors[0]) + (y - src(anchors[0]))
  const last = anchors[anchors.length - 1]
  if (y >= src(last)) return dst(last) + (y - src(last))

  for (let i = 0; i < anchors.length - 1; i++) {
    const a = anchors[i]
    const b = anchors[i + 1]
    const sa = src(a)
    const sb = src(b)
    if (y >= sa && y <= sb) {
      const span = sb - sa
      if (span <= 0.001) return dst(a)
      const t = (y - sa) / span
      return dst(a) + t * (dst(b) - dst(a))
    }
  }
  return y
}

export interface ConnectorGeometry {
  fill: string
  topStroke: string
  bottomStroke: string
}

/**
 * Builds the smooth Winc / JetBrains cubic Bezier ribbon SVG paths connecting
 * [ly0, ly1] on the left edge (x = 0) to [ry0, ry1] on the right edge (x = width).
 */
export function buildConnectorPath(
  ly0: number,
  ly1: number,
  ry0: number,
  ry1: number,
  width: number,
): ConnectorGeometry {
  const minBand = 2
  let y0L = ly0
  let y1L = ly1
  if (y1L - y0L < minBand) {
    const mid = (y0L + y1L) / 2
    y0L = mid - minBand / 2
    y1L = mid + minBand / 2
  }
  let y0R = ry0
  let y1R = ry1
  if (y1R - y0R < minBand) {
    const mid = (y0R + y1R) / 2
    y0R = mid - minBand / 2
    y1R = mid + minBand / 2
  }
  const cx1 = +(width * 0.52).toFixed(2)
  const cx2 = +(width - cx1).toFixed(2)
  const w = +width.toFixed(2)
  const f = (n: number) => +n.toFixed(2)

  const topStroke = `M 0 ${f(y0L)} C ${cx1} ${f(y0L)}, ${cx2} ${f(y0R)}, ${w} ${f(y0R)}`
  const bottomStroke = `M 0 ${f(y1L)} C ${cx1} ${f(y1L)}, ${cx2} ${f(y1R)}, ${w} ${f(y1R)}`
  const fill = `${topStroke} L ${w} ${f(y1R)} C ${cx2} ${f(y1R)}, ${cx1} ${f(y1L)}, 0 ${f(y1L)} Z`
  return {fill, topStroke, bottomStroke}
}

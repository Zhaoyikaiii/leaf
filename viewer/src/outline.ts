import type {Document} from './api'

export type Headings = NonNullable<Document['headings']>
export interface Section { index: number; top: number }

function offsetReader(viewport: HTMLElement) {
  const parent = viewport.offsetParent
  let top: number | undefined, rect: DOMRect, scale: number, scroll: number
  return (heading: HTMLElement) => {
    if (heading.offsetParent === parent) return heading.offsetTop - (top ??= viewport.offsetTop)
    if (!rect) {
      rect = viewport.getBoundingClientRect()
      scale = rect.height / parseFloat(getComputedStyle(viewport).height) || 1
      scroll = viewport.scrollTop
    }
    return scroll + (heading.getBoundingClientRect().top - rect.top) / scale
  }
}

export function headingOffset(viewport: HTMLElement, heading: HTMLElement) {
  return offsetReader(viewport)(heading)
}

export function measureSections(viewport: HTMLElement, targets: (HTMLElement | undefined)[]) {
  const offset = offsetReader(viewport), sections: Section[] = []
  targets.forEach((node, index) => { if (node) sections.push({index, top: offset(node)}) })
  return sections
}

export function headingTargets(article: HTMLElement, headings: Headings) {
  const rendered = Array.from(article.querySelectorAll<HTMLElement>(':is(h2,h3,h4,h5,h6):not(.note-embed *)'))
  if (rendered.length === headings.length) return rendered
  const byText = new Map<string, HTMLElement[]>()
  for (const node of rendered) {
    const text = node.textContent || ''
    if (!byText.has(text)) byText.set(text, [])
    byText.get(text)!.push(node)
  }
  return headings.map((h) => byText.get(h.text)?.shift())
}

export function sectionAt(sections: Section[], scrollTop: number, maxScroll: number) {
  if (scrollTop <= 0 || !sections.length) return 0
  if (scrollTop >= maxScroll - 1) return sections[sections.length - 1].index
  let lo = 0, hi = sections.length
  while (lo < hi) {
    const mid = (lo + hi) >>> 1
    if (sections[mid].top <= scrollTop + 16) lo = mid + 1
    else hi = mid
  }
  return sections[Math.max(0, lo - 1)].index
}

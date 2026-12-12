import type {Document} from './api'

export type Headings = NonNullable<Document['headings']>

// Both elements normally share the card as their offset parent. Using layout
// coordinates avoids accumulating rounding error across very long scaled notes.
export function headingOffset(viewport: HTMLElement, heading: HTMLElement) {
  if (heading.offsetParent === viewport.offsetParent) return heading.offsetTop - viewport.offsetTop
  const rect = viewport.getBoundingClientRect()
  const scale = rect.height / parseFloat(getComputedStyle(viewport).height) || 1
  return viewport.scrollTop + (heading.getBoundingClientRect().top - rect.top) / scale
}

export function headingTargets(article: HTMLElement, headings: Headings) {
  const rendered = Array.from(article.querySelectorAll<HTMLElement>(':is(h2,h3,h4,h5,h6):not(.note-embed *)'))
  if (rendered.length === headings.length) return rendered
  // The index and Markdown renderer may disagree about a heading. Match
  // repeated titles in document order rather than jumping to the first one.
  const byText = new Map<string, HTMLElement[]>()
  for (const node of rendered) {
    const text = node.textContent || ''
    if (!byText.has(text)) byText.set(text, [])
    byText.get(text)!.push(node)
  }
  return headings.map((h) => byText.get(h.text)?.shift())
}

export interface Section {
  index: number
  top: number
}

export function sectionAt(sections: Section[], scrollTop: number, maxScroll: number) {
  if (scrollTop <= 0 || !sections.length) return 0
  if (scrollTop >= maxScroll - 1) return sections[sections.length - 1].index
  // jumpTo leaves a 12px inset. Allow a few pixels for fractional canvas scales.
  let lo = 0,
    hi = sections.length
  while (lo < hi) {
    const mid = (lo + hi) >>> 1
    if (sections[mid].top <= scrollTop + 16) lo = mid + 1
    else hi = mid
  }
  return sections[Math.max(0, lo - 1)].index
}

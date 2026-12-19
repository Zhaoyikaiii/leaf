import {bounds, cardFitZoom, type Rect} from './boardGeometry.ts'
import type {Card, Walk} from './useWalk.ts'

// Only explicit framing reserves space for the overlay. Toggling the
// directory itself must not move the graph or the user's camera.
function libraryInset(plot: Element) {
  const library = plot.parentElement!.querySelector<HTMLElement>('.library:not([hidden])')
  if (!library || plot.clientWidth < 800) return 0
  if (library.dataset?.open === 'false' || library.dataset?.peek === 'true') return 0
  return library.offsetLeft + library.offsetWidth
}

function headerHeight(plot: Element) {
  return plot.parentElement!.getBoundingClientRect().top - plot.getBoundingClientRect().top
}

// Corner overlays can cover a corner of a tile, but never reserve a whole row.
export function tilingArea(plot: Element) {
  const left = libraryInset(plot) + 12
  const top = Math.round(headerHeight(plot)) + (plot.parentElement!.querySelector('.scope-tools') ? 44 : 12)
  const controls = plot.querySelector<HTMLElement>('.canvas-toolbar')
  const bottom = controls ? controls.offsetTop - 10 : plot.clientHeight - 64
  return {left, top, bottom, width: plot.clientWidth - left - 12, height: bottom - top}
}

export function readingArea(plot: Element, cardWidth: number) {
  const {clientHeight: height, clientWidth: width} = plot
  const left = libraryInset(plot)
  const top = headerHeight(plot) + (width - left - cardWidth < 144 ? 72 : plot.parentElement!.querySelector('.scope-tools') ? 54 : 20)
  const controls = plot.querySelector<HTMLElement>('.canvas-toolbar')
  let bottom = controls ? controls.offsetTop - 14 : height - 74
  const mini = plot.querySelector<HTMLElement>('.minimap')
  if (mini?.offsetHeight && mini.offsetLeft <= (width + left + cardWidth) / 2 + 10) bottom = Math.min(bottom, mini.offsetTop - 14)
  const actions = plot.closest('.workspace-body')?.querySelector('.canvas-actions')?.getBoundingClientRect()
  const bounds = plot.getBoundingClientRect()
  if (actions && actions.right > bounds.left) bottom = Math.min(bottom, actions.top - bounds.top - 12)
  return {left: left + 16, top, bottom, width: width - left - 32, height: Math.max(80, bottom - top)}
}

export function cardCamera(plot: Element, rect: Rect & Pick<Card, 'originalSize'>, tiled = !!rect.originalSize) {
  const area = tiled ? tilingArea(plot) : readingArea(plot, rect.w)
  const zoom = cardFitZoom(area.width, area.height, rect.w, rect.h)
  // Keep the first row against the top edge even when minimum widths force a zoom-out.
  if (tiled) return {
    zoom,
    x: area.left - plot.clientWidth / 2 - rect.x * zoom,
    y: area.top - plot.clientHeight / 2 - rect.y * zoom,
  }
  return {
    zoom,
    x: area.left + (area.width - plot.clientWidth) / 2 - (rect.x + rect.w / 2) * zoom,
    y: (area.top + area.bottom - plot.clientHeight) / 2 - (rect.y + rect.h / 2) * zoom,
  }
}

export type CardAction = 'locate' | 'fit' | 'reset' | 'jump' | 'resize'

export function walkCamera(plot: Element, {visible, active, jump}: Pick<Walk, 'visible' | 'active' | 'jump'>, action: CardAction) {
  if (action === 'jump' || action === 'resize') {
    if (!jump || (action === 'resize' && !jump.fit)) return
    action = jump.fit ? 'fit' : 'locate'
  }
  return action === 'fit'
    ? cardCamera(plot, visible.length === 1 ? visible[0] : bounds(visible), jump?.tiled)
    : cardCamera(plot, visible.find(c => c.path === active)!)
}

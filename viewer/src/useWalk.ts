import {useEffect, useState} from 'react'
import {native} from './api'
import {place, type Rect} from './boardGeometry'
import type {Point} from './graphDrawing'

export interface Card extends Rect {
  path: string
}
interface Hop {
  from: string
  to: string
}
interface Layout {
  items: Card[]
  hops: Hop[]
  history: string[]
  index: number
}
interface State extends Layout {
  root: string
  jump: {to: string; from?: string} | null
}
const blank: Layout = {items: [], hops: [], history: [], index: -1}
const storage = () => (native ? localStorage : sessionStorage)
const storageKey = (root: string) => 'leaf.walk.v1.' + root

function restore(root: string): State {
  const empty = {...blank, root, jump: null}
  if (!root) return empty
  try {
    const raw = storage().getItem(storageKey(root))
    if (!raw) return empty
    const {items, hops, history, index}: Layout = JSON.parse(raw)
    if (
      !items.every(
        (c) => typeof c.path === 'string' && [c.x, c.y, c.w, c.h].every(Number.isFinite) && c.w >= 240 && c.h >= 190
      )
    )
      return empty
    const paths = new Set(items.map((c) => c.path))
    if (
      paths.size !== items.length ||
      !hops.every((e) => paths.has(e.from) && paths.has(e.to)) ||
      !history.every((p) => paths.has(p)) ||
      !Number.isInteger(index) ||
      index < 0 ||
      index >= history.length
    )
      return empty
    return {root, items, hops, history, index, jump: {to: history[index]}}
  } catch {
    return empty
  }
}

function visit(prev: State, path: string) {
  if (prev.history[prev.index] === path) return prev
  const history = [...prev.history.slice(0, prev.index + 1), path].slice(-200)
  return {...prev, history, index: history.length - 1}
}

export function useWalk(root: string) {
  const [state, setState] = useState(() => restore(root))
  if (state.root !== root) setState(restore(root))
  const {items, hops, history, index, jump} = state
  const active = history[index] ?? null

  useEffect(() => {
    if (!state.root) return
    // Keep only the layout and walk order. Markdown always comes from Leaf.
    const save = () => {
      try {
        if (items.length) storage().setItem(storageKey(state.root), JSON.stringify({items, hops, history, index}))
        else storage().removeItem(storageKey(state.root))
      } catch {
        /* Browsers may disable session storage. */
      }
    }
    const timer = setTimeout(save, 120)
    window.addEventListener('pagehide', save)
    return () => {
      clearTimeout(timer)
      window.removeEventListener('pagehide', save)
    }
  }, [state.root, items, hops, history, index])

  function open(path: string, from?: string, anchor?: Point) {
    setState((prev) => {
      const source = prev.items.find((c) => c.path === from)
      let items = prev.items
      if (!items.some((c) => c.path === path)) {
        const w = Math.max(282, Math.min(390, window.innerWidth - 32))
        const h = Math.max(270, Math.min(466, window.innerHeight - 210))
        const rect = place(items, source, w, h)
        if (anchor && !items.length) {
          rect.x = anchor.x + 65
          rect.y = anchor.y - h / 2
        }
        items = [...items, {path, ...rect}]
      }
      let hops = prev.hops
      if (source && source.path !== path && !hops.some((e) => e.from === source.path && e.to === path)) {
        hops = [...hops, {from: source.path, to: path}]
      }
      const next = visit(prev, path)
      return {...next, items, hops, jump: {to: path, from: source?.path}}
    })
  }
  function close(path: string) {
    setState((prev) => {
      const items = prev.items.filter((c) => c.path !== path)
      if (!items.length) return {...blank, root, jump: null}
      const hops = prev.hops.filter((e) => e.from !== path && e.to !== path)
      const history = prev.history.filter((s) => s !== path)
      let index = prev.history.slice(0, prev.index + 1).filter((s) => s !== path).length - 1
      if (!history.length) history.push(items[items.length - 1].path)
      index = Math.max(0, index)
      return {
        ...prev,
        items,
        hops,
        history,
        index,
        jump: prev.history[prev.index] === path ? {to: history[index]} : prev.jump,
      }
    })
  }
  function change(path: string, rect: Rect) {
    setState((prev) => ({...prev, items: prev.items.map((c) => (c.path === path ? {...rect, path} : c))}))
  }
  function step(delta: number) {
    setState((prev) => {
      const index = prev.index + delta
      return prev.history[index] ? {...prev, index, jump: {to: prev.history[index]}} : prev
    })
  }
  function activate(path: string) {
    // Manual selection should not move the sheet out from under the pointer.
    setState((prev) => (prev.history[prev.index] === path ? prev : {...visit(prev, path), jump: null}))
  }
  return {items, hops, active, history, index, jump, open, close, change, step, activate}
}
export type Walk = ReturnType<typeof useWalk>

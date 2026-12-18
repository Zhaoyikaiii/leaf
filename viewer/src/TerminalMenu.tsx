import {useLayoutEffect, useRef, type KeyboardEvent} from 'react'
import {createPortal} from 'react-dom'
import {tr} from './i18n.ts'
import {Icon} from './Icon'

export type MenuPoint = {x: number; y: number}
export type TerminalAction = {
  label: string
  run: () => void
  icon?: string
  hint?: string
  divider?: boolean
  danger?: boolean
}

export function TerminalMenu({point, dismiss, actions}: {
  point: MenuPoint
  dismiss: (value: null) => void
  actions: TerminalAction[]
}) {
  const menu = useRef<HTMLDivElement>(null)
  const previous = useRef<HTMLElement | null>(null)
  useLayoutEffect(() => {
    const el = menu.current!
    const {width, height} = el.getBoundingClientRect()
    el.style.left = Math.max(8, Math.min(point.x, window.innerWidth - width - 8)) + 'px'
    el.style.top = Math.max(8, Math.min(point.y, window.innerHeight - height - 8)) + 'px'
    if (document.activeElement instanceof HTMLElement && !el.contains(document.activeElement)) {
      previous.current = document.activeElement
    }
    el.querySelector('button')?.focus({preventScroll: true})
    const close = (e: Event) => {
      if (e.target instanceof Node && el.contains(e.target)) return
      // An unrelated terminal can scroll continuously as output arrives.
      if (e.type === 'scroll' && e.target instanceof Element && !e.target.contains(previous.current)) return
      dismiss(null)
    }
    window.addEventListener('pointerdown', close, true)
    window.addEventListener('scroll', close, true)
    window.addEventListener('wheel', close, {passive: true})
    window.addEventListener('resize', close)
    window.addEventListener('blur', close)
    return () => {
      window.removeEventListener('pointerdown', close, true)
      window.removeEventListener('scroll', close, true)
      window.removeEventListener('wheel', close)
      window.removeEventListener('resize', close)
      window.removeEventListener('blur', close)
    }
  }, [point, dismiss])

  const keys = (e: KeyboardEvent<HTMLDivElement>) => {
    e.stopPropagation()
    if (e.key === 'Escape' || e.key === 'Tab') {
      if (e.key === 'Escape') e.preventDefault()
      dismiss(null)
      previous.current?.focus({preventScroll: true})
      return
    }
    const items = Array.from(e.currentTarget.querySelectorAll('button'))
    const index = items.indexOf(document.activeElement as HTMLButtonElement)
    const next = e.key === 'Home' ? 0 : e.key === 'End' ? items.length - 1
      : e.key === 'ArrowDown' ? (index + 1) % items.length
      : e.key === 'ArrowUp' ? (index + items.length - 1) % items.length : -1
    if (next < 0) return
    e.preventDefault()
    items[next].focus()
  }

  return createPortal(
    <div className="file-menu terminal-context-menu" ref={menu} role="menu" aria-label={tr('终端操作')}
      onKeyDown={keys} onContextMenu={e => { e.preventDefault(); e.stopPropagation() }}>
      {actions.map(action => (
        <button key={action.label} type="button" role="menuitem" tabIndex={-1} title={action.hint}
          className={action.danger ? 'danger' : undefined} data-divider={action.divider}
          onClick={() => { dismiss(null); previous.current?.focus({preventScroll: true}); action.run() }}>
          {action.icon && <Icon name={action.icon} />}<span>{action.label}</span>
        </button>
      ))}
    </div>,
    document.body,
  )
}

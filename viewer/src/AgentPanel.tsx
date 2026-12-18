import {useDesk} from './desk'
import {groupLabel} from './groupState'
import {tr} from './i18n.ts'
import {useEffect, useLayoutEffect, useRef, useState} from 'react'
import {AgentCard, providerDisplayName} from './AgentCard'
import {HerdrHub} from './HerdrHub'
import {Icon} from './Icon'
import type {Board} from './WalkLayer'
import {useExternalTerminals, type AgentCardState, type AgentController} from './useAgentCards'
import {terminalHeading} from './agentLabels'
import {TerminalMenu, type MenuPoint} from './TerminalMenu'
import type {HerdrTerminal} from './api'

function TerminalHeading({controller, card, live}: {controller: AgentController; card: AgentCardState; live?: HerdrTerminal}) {
  const [menu, setMenu] = useState<MenuPoint | null>(null)
  const {name, state, label} = terminalHeading(card, live)
  const terminal = card.terminal!
  const title = [...new Set([name, terminal, live?.cwd, card.error].filter(Boolean))].join(' · ')
  const hasMenu = controller.herdr?.app_available !== false
  return (
    <div className="terminal-heading" data-state={state}>
      {hasMenu ? (
        <button type="button" title={title} aria-haspopup="menu" aria-expanded={!!menu}
          onClick={e => {
            const {left, bottom} = e.currentTarget.getBoundingClientRect()
            setMenu({x: left, y: bottom + 4})
          }}>
          <strong>{name}</strong><Icon name="down" />
        </button>
      ) : <strong title={title}>{name}</strong>}
      <span role="status">{label}</span>
      {hasMenu && menu && <TerminalMenu point={menu} dismiss={setMenu} actions={[
        {label: tr('预览'), hint: tr('在 Herdr 中悬停预览该终端 (Peek)'), run: () => void controller.focusHerdr(card.id, terminal, 'peek')},
        {label: tr('在 Herdr 中打开'), run: () => void controller.focusHerdr(card.id, terminal, 'focus')},
      ]} />}
    </div>
  )
}

export function AgentPanel({board, controller}: {board: Board; controller: AgentController}) {
  const {openSettings} = useDesk()
  const {cards, activeId, panelOpen, hubOpen, activate, openHub, hide} = controller
  const panel = useRef<HTMLElement>(null)
  const returning = useRef(false)
  const current = cards.find(c => c.id === activeId)
  const connecting = current?.status === 'connecting'
  const address = panelOpen && !hubOpen ? current?.terminal : undefined
  const bound = address ? controller.herdr?.terminals?.find(t => t.address === address) : undefined
  const external = useExternalTerminals(controller, !!address && !bound)
  const live = bound ?? (address ? external.data?.find(t => t.address === address) : undefined)
  const [expanded, setExpanded] = useState(false)
  useEffect(() => {
    if (!panelOpen) setExpanded(false)
  }, [panelOpen])
  useLayoutEffect(() => {
    if (!returning.current) return
    if (!hubOpen || !panelOpen) { returning.current = false; return }
    const fallback = panel.current?.querySelector<HTMLButtonElement>('.herdr-scope-tab[aria-selected=true]')
      ?? panel.current?.querySelector<HTMLButtonElement>('.herdr-hub button')
    // A connecting session can briefly move from Idle to Running. Wait for
    // its final row before scrolling, unless the user already moved focus.
    if (connecting && fallback) {
      fallback.focus({preventScroll: true})
      return
    }
    returning.current = false
    if (document.activeElement !== document.body && document.activeElement !== fallback) return
    const target = panel.current?.querySelector<HTMLButtonElement>('[data-return-target=true]') ?? fallback
    target?.focus({preventScroll: true})
    target?.scrollIntoView({block: 'nearest'})
  }, [hubOpen, panelOpen, connecting])
  if (!cards.length && !hubOpen) return null

  function openNote(path: string) {
    if (expanded) setExpanded(false)
    if (panel.current && panel.current.offsetWidth >= window.innerWidth - 16) hide()
    board.walk.open(path)
  }
  const conversations = cards.filter(c => !c.terminal)
  const backToList = () => {
    returning.current = true
    openHub()
  }
  return (
    <aside className="agent-panel" id="agent-panel" aria-label={tr('AI 助手与终端面板')} ref={panel} hidden={!panelOpen}
      data-expanded={expanded} onKeyDown={(e) => {
        if (e.target instanceof Element && e.target.closest('dialog')) { e.stopPropagation(); return }
        if (e.key === 'Escape' && !e.nativeEvent.isComposing && !e.defaultPrevented) {
          e.preventDefault()
          if (expanded) setExpanded(false)
          else if (!hubOpen) backToList()
          else { hide(); document.querySelector<HTMLButtonElement>('.herdr-launch')?.focus() }
        }
      }}>
      <header className="agent-panel-header">
        {hubOpen ? <h2>{tr('终端列表')}</h2> : (
          <>
            <button type="button" className="terminal-back" onClick={backToList} aria-label={tr('返回终端列表')} title={tr('返回终端列表')}>
              <Icon name="left" />{address ? tr('返回') : tr('返回终端列表')}
            </button>
            {address && current && <TerminalHeading key={current.id} controller={controller} card={current} live={live} />}
          </>
        )}
        <button className="icon-button panel-expand" title={expanded ? tr('恢复侧栏') : tr('展开面板')} aria-label={expanded ? tr('恢复侧栏') : tr('展开面板')} onClick={() => setExpanded(!expanded)}><Icon name={expanded ? 'shrink' : 'expand'} /></button>
        <button className="icon-button" title={tr('收起终端面板')} aria-label={tr('收起终端面板')} onClick={hide}><Icon name="menu" /></button>
      </header>
      {panelOpen && board.terminals && (
        <HerdrHub key={controller.herdrScope} controller={controller} canvasTerminals={board.terminals} vaultRoot={board.walk.root} groupName={groupLabel(board.walk.group)} openSettings={() => openSettings('machines')} />
      )}
      {hubOpen && conversations.length > 0 && (
        <section className="agent-conversations" aria-label={tr('助手会话')}>
          <h3>{tr('助手会话')}</h3>
          {conversations.map(c => {
            const title = (c.sourcePath && (board.cards.get(c.sourcePath)?.title || c.sourcePath)) ||
              c.messages[0]?.text.split('\n')[0] || providerDisplayName(c.provider, controller.providers) || tr('新建对话')
            const pending = c.permissions.length > 0 || c.status === 'blocked'
            return (
              <div key={c.tabId}>
                <button type="button" data-return-target={c.id === activeId} onClick={() => activate(c.id)}>
                  <span>{title}</span>
                  {(pending || c.turnId) && <small>{pending ? tr('等待确认') : tr('运行中')}</small>}
                </button>
                <button type="button" className="icon-button" aria-label={tr('关闭会话 {0}', title)}
                  title={tr('关闭会话')} onClick={() => controller.close(c.id)}><Icon name="close" /></button>
              </div>
            )
          })}
        </section>
      )}
      {cards.map((card) => <AgentCard key={card.tabId} card={card} liveTerm={card.id === activeId ? live : undefined} active={panelOpen && !hubOpen && card.id === activeId} vaultRoot={board.walk.root}
        controller={controller} cards={board.cards} activeNote={board.walk.active} openNotes={board.walk.visible.map((c) => c.path)}
        openNote={openNote} />)}
    </aside>
  )
}

import {tr} from './i18n.ts'
import {useMemo, useState} from 'react'
import {errorText, type HerdrMachine, type HerdrTerminal} from './api'
import {Icon} from './Icon'
import {Modal} from './Search'
import {TerminalMenu, type MenuPoint, type TerminalAction} from './TerminalMenu'
import {groupTerminals, terminalLabels, terminalOrder} from './agentLabels'
import {useExternalTerminals, type AgentController} from './useAgentCards'
import type {CanvasTerminalsController} from './useCanvasTerminals'

const MACHINE_COLORS = ['#3b82f6', '#10b981', '#8b5cf6', '#f59e0b', '#ec4899', '#06b6d4']

export function machineAccent(name: string, local?: boolean): string {
  if (local || !name) return '#3b82f6'
  let hash = 0
  for (let i = 0; i < name.length; i++) hash = (hash * 31 + name.charCodeAt(i)) | 0
  return MACHINE_COLORS[Math.abs(hash) % (MACHINE_COLORS.length - 1) + 1]
}

export function machineLabel(term: Pick<HerdrTerminal, 'machine'>, coreName?: string): string {
  return term.machine || coreName || tr('本机')
}

function TerminalRow({term, title, status, active, current, disabled, open, actions}: {
  term: HerdrTerminal
  title: string
  status: string
  active: boolean
  current: boolean
  disabled: boolean
  open: () => void
  actions: TerminalAction[]
}) {
  const [menu, setMenu] = useState<MenuPoint | null>(null)
  const name = term.title || term.name || term.program || term.address
  return (
    <>
      <button type="button" className="herdr-term-row" data-return-target={current} disabled={disabled}
        aria-haspopup="menu" aria-expanded={!!menu} aria-label={tr('打开终端') + ' · ' + title}
        title={[title, term.program, term.cwd, tr('右键查看更多操作')].filter(Boolean).join('\n')}
        onClick={open}
        onContextMenu={e => {
          e.preventDefault()
          e.stopPropagation()
          if (disabled) return
          e.currentTarget.focus({preventScroll: true})
          setMenu({x: e.clientX, y: e.clientY})
        }}
        onKeyDown={e => {
          if (e.key !== 'ContextMenu' && !(e.shiftKey && e.key === 'F10')) return
          e.preventDefault()
          const rect = e.currentTarget.getBoundingClientRect()
          setMenu({x: rect.left + 16, y: rect.bottom})
        }}>
        <i className="herdr-status-dot" data-status={status} />
        <strong>{name}</strong>
        {active && <Icon name="layers" />}
        {name !== term.address && <code className="herdr-addr">{term.address}</code>}
      </button>
      {menu && <TerminalMenu point={menu} dismiss={setMenu} actions={actions} />}
    </>
  )
}

export function HerdrHub({controller, canvasTerminals, vaultRoot, groupName, openSettings}: {
  controller: AgentController
  canvasTerminals: CanvasTerminalsController
  vaultRoot: string
  groupName?: string
  openSettings?: () => void
}) {
  const {herdr, hubMachine, setHubMachine} = controller
  const machines = herdr?.machines || []
  const boundTerminals = herdr?.terminals || []
  const templates = herdr?.templates || []
  const localMachine = machines.find((m) => m.local)

  const [scope, setScope] = useState<'workspace' | 'external'>('workspace')
  const external = useExternalTerminals(controller, scope === 'external' && controller.hubOpen)
  const externalList = external.data || []
  const [idleExpanded, setIdleExpanded] = useState(false)
  const [confirmation, setConfirmation] = useState<{kind: 'single' | 'idle'; terms: HerdrTerminal[]} | null>(null)
  const [result, setResult] = useState('')
  const [showSpawn, setShowSpawn] = useState(false)
  const [spawnMachine, setSpawnMachine] = useState('')
  const [spawnCmd, setSpawnCmd] = useState('')
  const [spawnCwd, setSpawnCwd] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const activeSource = scope === 'workspace' ? boundTerminals : externalList

  const filteredTerminals = useMemo(() => {
    const list = activeSource.filter((t) => {
      if (!hubMachine) return true
      if (hubMachine === '__local__') return !t.machine
      return t.machine === hubMachine
    })
    return [...list].sort((a, b) => {
      if (scope === 'workspace') {
        const aCanvas = Number(canvasTerminals.hasTerminal(a.address))
        const bCanvas = Number(canvasTerminals.hasTerminal(b.address))
        if (aCanvas !== bCanvas) return bCanvas - aCanvas
      }
      if (!!a.machine !== !!b.machine) return Number(!!a.machine) - Number(!!b.machine)
      return Number(!!b.in_vault) - Number(!!a.in_vault)
    })
  }, [activeSource, hubMachine, scope, canvasTerminals])

  const groups = groupTerminals(filteredTerminals, scope === 'workspace' ? controller.cards : [])
  const labels = terminalLabels()
  const confirmTitle = confirmation?.kind === 'single' ? tr('结束终端 {0}？', confirmation.terms[0].address)
    : tr('结束 {0} 个空闲终端？', confirmation?.terms.length || 0)
  const endProcesses = async () => {
    if (busy || !confirmation) return
    const targets = confirmation.terms
    setBusy(true); setError(''); setResult('')
    try {
      if (confirmation.kind === 'single') {
        const term = targets[0]
        if (!boundTerminals.some(t => t.address === term.address && t.pid === term.pid)) {
          setError(tr('终端已断开'))
          return
        }
        await controller.killTerminal(term.address)
        canvasTerminals.removeByAddress(term.address)
        return
      }
      const {ended, failures} = await controller.clearIdleTerminals(targets)
      for (const address of ended) canvasTerminals.removeByAddress(address)
      setResult(tr('已结束 {0} 个，跳过 {1} 个，失败 {2} 个', ended.length, targets.length - ended.length - failures.length, failures.length))
      setError(failures.join('\n'))
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false); setConfirmation(null)
    }
  }

  const countFor = (m: HerdrMachine) =>
    activeSource.filter((t) => (m.local ? !t.machine : t.machine === m.name)).length

  const handleBindExternal = async (term: HerdrTerminal, placeOnCanvas: boolean) => {
    if (busy) return
    setBusy(true); setError('')
    try {
      const bound = await controller.bindTerminal(term.address)
      setScope('workspace')
      if (placeOnCanvas) await canvasTerminals.place(bound)
      else await controller.openTerminalInPanel(bound)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const handleSpawn = async (dest: 'canvas' | 'panel') => {
    if (busy) return
    setBusy(true); setError('')
    try {
      const targetMachine = spawnMachine === '__local__' ? '' : spawnMachine
      const term = await controller.spawnTerminal({
        vault_root: vaultRoot,
        machine: targetMachine || undefined,
        command: spawnCmd.trim() || undefined,
        cwd: spawnCwd.trim() || undefined,
      })
      setShowSpawn(false); setSpawnCmd(''); setSpawnCwd(''); setScope('workspace')
      if (dest === 'canvas') await canvasTerminals.place(term)
      else await controller.openTerminalInPanel(term)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  const unlink = async (term: HerdrTerminal) => {
    setBusy(true); setError('')
    try {
      await controller.unbindTerminal(term.address)
      canvasTerminals.removeByAddress(term.address)
    } catch (e) {
      setError(errorText(e))
    } finally {
      setBusy(false)
    }
  }

  function renderTerminal(term: HerdrTerminal, group: keyof typeof groups) {
    const onCanvas = scope === 'workspace' && canvasTerminals.hasTerminal(term.address)
    const hidden = onCanvas && canvasTerminals.isMinimized(term.address)
    const active = onCanvas && !hidden
    const session = controller.cards.find(card => card.terminal === term.address)
    const actions: TerminalAction[] = scope === 'external' ? [
      {label: tr('关联'), run: () => void handleBindExternal(term, false)},
      {label: tr('关联并放画布'), run: () => void handleBindExternal(term, true)},
    ] : [
      {
        label: active ? tr('在画布上隐藏') : hidden ? tr('在画布上恢复') : tr('放到画布'),
        run: () => active ? canvasTerminals.hideByAddress(term.address) : void canvasTerminals.place(term),
      },
      {label: tr('取消关联'), hint: tr('从当前工作区取消关联（不结束终端进程）'), run: () => void unlink(term)},
      {label: tr('结束进程'), danger: true, divider: true, run: () => setConfirmation({kind: 'single', terms: [term]})},
    ]
    if (session) {
      actions.splice(1, 0, {label: tr('断开连接'), hint: tr('断开连接，保留 Herdr 终端'), run: () => controller.close(session.id)})
    }
    const title = [term.title || term.name || term.program, !term.machine && machineLabel(term, localMachine?.name),
      term.address, labels[group], active && tr('在画布')].filter(Boolean).join(' · ')
    return (
      <TerminalRow key={term.address + ':' + term.pid} term={term} title={title} status={group} active={active}
        current={session?.id === controller.activeId} disabled={busy} open={() => void controller.openTerminalInPanel(term)} actions={actions} />
    )
  }

  if (!herdr?.available) {
    return (
      <section className="herdr-hub" hidden={!controller.hubOpen} aria-label={tr('工作区终端')}>
        <div className="herdr-hub-empty">
          <Icon name="terminal" />
          <strong>{tr('未检测到 Herdr (hc)')}</strong>
          <p>{tr('安装并启动 herdr-core (hc) 后，即可在当前工作区启动或关联本机及 SSH 远端机器的终端。')}</p>
          <button type="button" className="plain-button" onClick={() => void controller.refreshHerdr()}>
            <Icon name="refresh" />{tr('重新检测')}
          </button>
        </div>
      </section>
    )
  }

  return (
    <section className="herdr-hub" hidden={!controller.hubOpen} aria-label={tr('工作区终端')}>
      <div className="herdr-filter-stack">
        <div className="herdr-hub-bar">
          <div className="herdr-scope-tabs" role="tablist" aria-label={tr('会话范围')}>
            <button type="button" role="tab" aria-selected={scope === 'workspace'} className="herdr-scope-tab"
              title={groupName ? tr('仅显示「{0}」关联的会话', groupName) : tr('当前工作区会话')}
              onClick={() => setScope('workspace')}>
              {tr('当前工作区 ')}<small>{boundTerminals.length}</small>
            </button>
            <button type="button" role="tab" aria-selected={scope === 'external'} className="herdr-scope-tab"
              title={tr('查看尚未关联到当前工作区的其他 Herdr 会话')}
              onClick={() => setScope('external')}>
              {tr('未关联')}{scope === 'external' ? <small> {externalList.length}</small> : null}
            </button>
          </div>
          <div className="herdr-hub-actions">
            <button type="button" className="herdr-action-chip" data-active={showSpawn} onClick={() => {
              setSpawnMachine(hubMachine || '__local__')
              setShowSpawn((v) => !v)
            }}>
              <Icon name="plus" /><span>{tr('新建')}</span>
            </button>
            <button type="button" className="icon-button" title={tr('刷新列表')} aria-label={tr('刷新列表')} onClick={() => {
              void controller.refreshHerdr()
              if (scope === 'external') void external.refetch()
            }}>
              <Icon name="refresh" />
            </button>
            {openSettings && (
              <button type="button" className="icon-button" title={tr('机器与 MCP 配置')} aria-label={tr('机器与 MCP 配置')} onClick={openSettings}>
                <Icon name="settings" />
              </button>
            )}
          </div>
        </div>

        <div className="herdr-machine-pills" role="tablist" aria-label={tr('按机器筛选')}>
          <button type="button" role="tab" aria-selected={!hubMachine} className="herdr-machine-pill"
            onClick={() => setHubMachine('')}>
            <span>{tr('全部机器')}</span>
            <small>{activeSource.length}</small>
          </button>
          {machines.map((m) => {
            const key = m.local ? '__local__' : m.name
            const color = machineAccent(m.name, m.local)
            const selected = hubMachine === key
            const online = m.local || m.state === 'connected'
            return (
              <button key={key} type="button" role="tab" aria-selected={selected} className="herdr-machine-pill"
                title={[m.host || m.name, m.target, m.version && 'hc ' + m.version, m.state].filter(Boolean).join(' · ')}
                onClick={() => setHubMachine(selected ? '' : key)}>
                <i className="herdr-dot" data-online={online} style={{background: online ? color : undefined}} />
                <span>{m.local ? tr('本机') : m.name}</span>
                <small>{countFor(m)}</small>
              </button>
            )
          })}
        </div>
      </div>

      {showSpawn && (
        <div className="herdr-inline-form">
          <div className="herdr-form-title">{tr('在当前工作区启动新终端')}</div>
          <div className="herdr-form-row">
            <select aria-label={tr('目标机器')} value={spawnMachine} onChange={(e) => setSpawnMachine(e.target.value)}>
              {machines.map((m) => (
                <option key={m.local ? '__local__' : m.name} value={m.local ? '__local__' : m.name}>
                  {m.local ? tr('本机 ({0})', m.name) : `${m.name}${m.state ? ' · ' + m.state : ''}`}
                </option>
              ))}
            </select>
            <input placeholder={tr('命令或模板（留空启动默认 Shell）')} value={spawnCmd} onChange={(e) => setSpawnCmd(e.target.value)} />
          </div>
          <div className="herdr-preset-chips">
            <button type="button" className="herdr-action-chip" data-active={!spawnCmd} onClick={() => setSpawnCmd('')}>{tr('默认 Shell')}</button>
            {templates.map((tpl) => (
              <button key={tpl.name} type="button" className="herdr-action-chip" data-active={spawnCmd === tpl.name}
                title={tpl.description || tpl.command} onClick={() => setSpawnCmd(tpl.name)}>{tpl.name}</button>
            ))}
            {['agy', 'codex', 'claude'].filter((n) => !templates.some((t) => t.name === n)).map((name) => (
              <button key={name} type="button" className="herdr-action-chip" data-active={spawnCmd === name}
                onClick={() => setSpawnCmd(name)}>{name}</button>
            ))}
          </div>
          <input placeholder={spawnMachine && spawnMachine !== '__local__' ? tr('远端目录（留空使用远端主目录）') : tr('工作目录（留空使用当前知识库目录）')}
            value={spawnCwd} onChange={(e) => setSpawnCwd(e.target.value)} />
          <div className="herdr-form-actions">
            <button type="button" className="plain-button" onClick={() => setShowSpawn(false)}>{tr('取消')}</button>
            <button type="button" className="plain-button" disabled={busy} onClick={() => void handleSpawn('panel')}>{tr('侧栏打开')}</button>
            <button type="button" className="primary-button" disabled={busy} onClick={() => void handleSpawn('canvas')}>{tr('放到画布')}</button>
          </div>
        </div>
      )}

      {confirmation && (
        <Modal title={confirmTitle} className="herdr-cleanup" close={() => { if (!busy) setConfirmation(null) }}>
          <h2>{confirmTitle}</h2>
          <p>{confirmation.kind === 'single' ? tr('结束进程后，未保存的内容可能丢失。')
            : tr('将结束以下终端进程，未保存的内容可能丢失。状态发生变化的终端会跳过。')}</p>
          <ul>
            {confirmation.terms.map(term => (
              <li key={term.address}>
                <strong>{term.title || term.name || term.program || term.address}</strong>
                <code>{machineLabel(term, localMachine?.name)} · {term.address}</code>
              </li>
            ))}
          </ul>
          <div className="herdr-form-actions">
            <button type="button" className="plain-button" disabled={busy} onClick={() => setConfirmation(null)}>{tr('取消')}</button>
            <button type="button" className="plain-button danger" disabled={busy} onClick={() => void endProcesses()}>
              {busy ? tr('正在清理…') : tr('结束进程')}
            </button>
          </div>
        </Modal>
      )}
      {result && <div className="herdr-cleanup-result" role="status">
        {result}
        <button type="button" className="icon-button" aria-label={tr('关闭')} onClick={() => { setResult(''); setError('') }}><Icon name="close" /></button>
      </div>}
      {scope === 'external' && external.error && <div className="agent-inline-error" role="alert">{errorText(external.error)}</div>}
      {error && <div className="agent-inline-error" role="alert">{error}</div>}

      <div className="herdr-term-list">
        {scope === 'external' && external.isLoading ? (
          <div className="herdr-term-empty">{tr('正在读取未关联会话…')}</div>
        ) : !filteredTerminals.length ? (
          <div className="herdr-term-empty">
            <p>{scope === 'workspace' ? tr('当前筛选下暂无工作区终端。') : tr('当前筛选下没有未关联的其他会话。')}</p>
            {scope === 'workspace' && (
              <div className="herdr-form-actions">
                <button type="button" className="plain-button" onClick={() => setScope('external')}>
                  {tr('查看未关联会话')}
                </button>
              </div>
            )}
          </div>
        ) : terminalOrder.map(group => {
          const items = groups[group]
          if (!items.length) return null
          const idle = group === 'idle'
          return (
            <section className="herdr-term-group" key={group} data-group={group} aria-label={labels[group]}>
              <div className="herdr-group-head">
                {idle ? (
                  <button type="button" aria-expanded={idleExpanded} onClick={() => setIdleExpanded(v => !v)}>
                    <Icon name={idleExpanded ? 'down' : 'right'} />{labels[group]} <small>{items.length}</small>
                  </button>
                ) : <span>{labels[group]} <small>{items.length}</small></span>}
                {idle && scope === 'workspace' && (
                  <button type="button" className="herdr-action-chip danger" disabled={busy}
                    onClick={() => setConfirmation({kind: 'idle', terms: items})}>{tr('一键清理')}</button>
                )}
              </div>
              {(!idle || idleExpanded) && items.map(term => renderTerminal(term, group))}
            </section>
          )
        })}
      </div>
    </section>
  )
}

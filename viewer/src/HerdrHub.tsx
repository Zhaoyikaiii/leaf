import {tr} from './i18n.ts'
import {useEffect, useMemo, useState} from 'react'
import {errorText, type HerdrMachine, type HerdrTerminal} from './api'
import {Icon} from './Icon'
import type {AgentController} from './useAgentCards'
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
  const [externalList, setExternalList] = useState<HerdrTerminal[]>([])
  const [loadingExternal, setLoadingExternal] = useState(false)
  const [showSpawn, setShowSpawn] = useState(false)
  const [spawnMachine, setSpawnMachine] = useState('')
  const [spawnCmd, setSpawnCmd] = useState('')
  const [spawnCwd, setSpawnCwd] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const loadExternal = async () => {
    setLoadingExternal(true); setError('')
    try {
      setExternalList(await controller.listExternalTerminals())
    } catch (err) {
      setError(errorText(err))
    } finally {
      setLoadingExternal(false)
    }
  }

  useEffect(() => {
    if (scope === 'external') void loadExternal()
  }, [scope, vaultRoot, groupName])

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

  const countFor = (m: HerdrMachine) =>
    activeSource.filter((t) => (m.local ? !t.machine : t.machine === m.name)).length

  const handleBindExternal = async (term: HerdrTerminal, placeOnCanvas: boolean) => {
    if (busy) return
    setBusy(true); setError('')
    try {
      const bound = await controller.bindTerminal(term.address)
      setExternalList((prev) => prev.filter((item) => item.address !== term.address))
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

  if (!herdr?.available) {
    return (
      <section className="herdr-hub" aria-label={tr('工作区终端')}>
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
    <section className="herdr-hub" aria-label={tr('工作区终端')}>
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
              if (scope === 'external') void loadExternal()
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

      {error && <div className="agent-inline-error" role="alert">{error}</div>}

      <div className="herdr-term-list">
        {scope === 'external' && loadingExternal ? (
          <div className="herdr-term-empty">{tr('正在读取未关联会话…')}</div>
        ) : !filteredTerminals.length ? (
          <div className="herdr-term-empty">
            <p>{scope === 'workspace' ? tr('当前筛选下暂无工作区终端。') : tr('当前筛选下没有未关联的其他会话。')}</p>
            {scope === 'workspace' && (
              <div className="herdr-form-actions">
                <button type="button" className="primary-button" onClick={() => { setSpawnMachine(hubMachine || '__local__'); setShowSpawn(true) }}>
                  <Icon name="plus" />{tr('新建终端')}
                </button>
                <button type="button" className="plain-button" onClick={() => setScope('external')}>
                  {tr('查看未关联会话')}
                </button>
              </div>
            )}
          </div>
        ) : filteredTerminals.map((term) => {
          const onCanvas = scope === 'workspace' && canvasTerminals.hasTerminal(term.address)
          const hiddenOnCanvas = onCanvas && canvasTerminals.isMinimized(term.address)
          const label = machineLabel(term, localMachine?.name)
          const color = machineAccent(term.machine || '', !term.machine)
          const title = term.title || term.name || term.program || term.address
          return (
            <div key={term.address} className="herdr-term-row" data-canvas={onCanvas && !hiddenOnCanvas}>
              <div className="herdr-term-main">
                <div className="herdr-term-head">
                  <span className="herdr-machine-tag" style={{'--machine-color': color} as React.CSSProperties}>
                    {term.machine || tr('本机')}
                  </span>
                  <i className="herdr-status-dot" data-status={term.status || 'idle'} title={term.status || 'live'} />
                  <strong title={title}>{title}</strong>
                  <code className="herdr-addr">{term.address}</code>
                </div>
                <div className="herdr-term-sub">
                  {term.program && <span className="herdr-prog">{term.program}</span>}
                  {term.cwd && <span className="herdr-cwd" title={term.cwd}>{term.cwd}</span>}
                  {!term.machine && label !== tr('本机') && <span className="herdr-host-tag">{label}</span>}
                </div>
              </div>
              <div className="herdr-term-ops">
                {scope === 'external' ? (
                  <>
                    <button type="button" className="herdr-action-chip" disabled={busy}
                      onClick={() => void handleBindExternal(term, true)}>{tr('关联并放画布')}</button>
                    <button type="button" className="herdr-action-chip" disabled={busy}
                      onClick={() => void handleBindExternal(term, false)}>{tr('关联')}</button>
                  </>
                ) : (
                  <>
                    <button type="button" className="herdr-action-chip" data-active={onCanvas && !hiddenOnCanvas}
                      title={onCanvas && !hiddenOnCanvas ? tr('点击隐藏画布终端（保持后台连接）') : hiddenOnCanvas ? tr('重新显示已隐藏的画布终端') : tr('将该终端作为卡片放到画布上')}
                      onClick={() => {
                        if (onCanvas && !hiddenOnCanvas) canvasTerminals.hideByAddress(term.address)
                        else void canvasTerminals.place(term)
                      }}>
                      <Icon name="layers" /><span>{onCanvas ? (hiddenOnCanvas ? tr('已隐藏') : tr('在画布')) : tr('放画布')}</span>
                    </button>
                    <button type="button" className="herdr-action-chip" title={tr('在侧栏打开终端')}
                      onClick={() => void controller.openTerminalInPanel(term)}>
                      <Icon name="terminal" /><span>{tr('打开')}</span>
                    </button>
                    <button type="button" className="herdr-action-chip" title={tr('从当前工作区取消关联（不结束终端进程）')}
                      onClick={async () => {
                        setError('')
                        try {
                          await controller.unbindTerminal(term.address)
                          canvasTerminals.removeByAddress(term.address)
                        } catch (e) { setError(errorText(e)) }
                      }}>{tr('取消关联')}</button>
                    <button type="button" className="icon-button" title={tr('结束终端 {0}', term.address)} aria-label={tr('结束终端 {0}', term.address)}
                      onClick={async () => {
                        setError('')
                        try {
                          await controller.killTerminal(term.address)
                          canvasTerminals.removeByAddress(term.address)
                        } catch (e) { setError(errorText(e)) }
                      }}><Icon name="close" /></button>
                  </>
                )}
              </div>
            </div>
          )
        })}
      </div>
    </section>
  )
}

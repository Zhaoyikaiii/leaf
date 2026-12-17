import {useEffect, useEffectEvent, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type PointerEvent} from 'react'
import {createPortal} from 'react-dom'
import {defaultKeymap, history, historyKeymap, indentWithTab} from '@codemirror/commands'
import {yaml as yamlLang} from '@codemirror/lang-yaml'
import {HighlightStyle, syntaxHighlighting} from '@codemirror/language'
import {Compartment, EditorState} from '@codemirror/state'
import {EditorView, highlightActiveLine, keymap, lineNumbers} from '@codemirror/view'
import {tags} from '@lezer/highlight'
import {agentApi, copyText, errorText, readStorage, workflowApi} from './api'
import {useDesk} from './desk'
import {Icon} from './Icon'
import {tr} from './i18n.ts'
import {WorkflowAIChat} from './WorkflowAIChat'
import {WorkflowCanvas, blockIcon, blockLabel, type Selection} from './WorkflowCanvas'
import {WorkflowInspector, entities, Field, relations, values} from './WorkflowInspector'
import {WorkflowRunDialog} from './WorkflowRunDialog'
import {useWorkflowApprovalRecords, useWorkflowRoot, WorkflowApprovalButtons} from './WorkflowControls'
import {WorkflowRunsView} from './WorkflowRunsView'
import {
  buildTraces, buildWorkflowAIPrompt, clampWindowFrame, copyPositions, defaultWindowFrame, describeCron, describeRun, dragWindowFrame, duplicateFlow,
  extractTraceOutcome, formatDuration, freshID, hasTrigger, ids, liveRunIndicator, parseAgentTrace, parseApprovalPrompt, placeBlock, readDraft, removeNode, resizeWindowFrame, start, toFlow, writeDraft,
  type AgentTraceNode, type Block, type Draft, type Flow, type Position, type ResizeEdge, type TraceOutcome, type TraceSpan, type WindowFrame, type WorkflowTrace, type WorkflowFocusRequest,
} from './workflows'
import type {ScheduledJob, WorkflowPlan, WorkflowRecord, WorkflowSimulation, WorkflowView} from './mygo'

type LocateAction = (record: WorkflowRecord) => (() => void) | undefined

const setupBlocks: Block[] = ['trigger', 'guard']
const actionBlocks: Block[] = ['scaffold', 'set_property', 'agent_prompt']
const windowStorageKey = 'leaf.workflow.window'
const resizeEdges: ResizeEdge[] = ['n', 's', 'e', 'w', 'ne', 'nw', 'se', 'sw']

const yamlReadOnly = new Compartment()
const yamlHighlight = HighlightStyle.define([
  {tag: [tags.propertyName, tags.attributeName], color: 'light-dark(#0f766e, #5eead4)'},
  {tag: [tags.string, tags.special(tags.string)], color: 'light-dark(#1d4ed8, #93c5fd)'},
  {tag: [tags.number, tags.integer, tags.float], color: 'light-dark(#b45309, #fbbf24)'},
  {tag: [tags.bool, tags.null, tags.atom, tags.keyword], color: 'light-dark(#7c3aed, #c4b5fd)'},
  {tag: tags.comment, color: 'var(--faint)', fontStyle: 'italic'},
  {tag: [tags.punctuation, tags.bracket, tags.brace], color: 'var(--muted)'},
])

function boundsOf(el: HTMLElement | null) {
  const parent = el?.parentElement
  return parent && parent.clientWidth > 0 && parent.clientHeight > 0
    ? {w: parent.clientWidth, h: parent.clientHeight}
    : {w: Math.max(480, window.innerWidth - 260), h: Math.max(360, window.innerHeight - 44)}
}

function initialWindowFrame(bw = Math.max(480, window.innerWidth - 260), bh = Math.max(360, window.innerHeight - 44)): WindowFrame {
  const saved = readStorage<Partial<WindowFrame> | null>(windowStorageKey, null)
  if (saved && typeof saved.x === 'number' && typeof saved.y === 'number' && typeof saved.w === 'number' && typeof saved.h === 'number') {
    return clampWindowFrame({x: saved.x, y: saved.y, w: saved.w, h: saved.h}, bw, bh)
  }
  return defaultWindowFrame(bw, bh)
}

function persistWindowFrame(frame: WindowFrame) {
  try { localStorage.setItem(windowStorageKey, JSON.stringify(frame)) } catch {}
}

function YamlEditor({value, disabled, onChange}: {value: string; disabled: boolean; onChange: (next: string) => void}) {
  const host = useRef<HTMLDivElement>(null)
  const viewRef = useRef<EditorView | null>(null)
  const syncingRef = useRef(false)
  const liveChange = useRef(onChange)
  liveChange.current = onChange
  const normalized = value.replace(/\r\n/g, '\n')
  const status = useMemo(() => {
    try {
      const parsed = readDraft(value)
      return {ok: true as const, count: parsed.workflows.length}
    } catch (e) {
      return {ok: false as const, message: errorText(e)}
    }
  }, [value])

  useEffect(() => {
    const parent = host.current
    if (!parent) return
    const view = new EditorView({
      parent,
      state: EditorState.create({
        doc: normalized,
        extensions: [
          lineNumbers(),
          highlightActiveLine(),
          history(),
          yamlLang(),
          syntaxHighlighting(yamlHighlight),
          keymap.of([indentWithTab, ...defaultKeymap, ...historyKeymap]),
          EditorView.lineWrapping,
          yamlReadOnly.of(EditorState.readOnly.of(disabled)),
          EditorView.updateListener.of(u => {
            if (u.docChanged && !syncingRef.current) liveChange.current(u.state.doc.toString())
          }),
        ],
      }),
    })
    viewRef.current = view
    return () => { view.destroy(); viewRef.current = null }
  }, [])

  useEffect(() => {
    viewRef.current?.dispatch({effects: yamlReadOnly.reconfigure(EditorState.readOnly.of(disabled))})
  }, [disabled])

  useEffect(() => {
    const view = viewRef.current
    if (!view) return
    const cur = view.state.doc.toString()
    if (cur !== normalized) {
      syncingRef.current = true
      view.dispatch({changes: {from: 0, to: cur.length, insert: normalized}})
      syncingRef.current = false
    }
  }, [normalized])

  return <div className="wf-yaml-wrap">
    <div className="wf-yaml-editor" ref={host} aria-label=".leaf/workflows.yaml" />
    <div className="wf-yaml-foot" data-ok={status.ok}>
      <Icon name={status.ok ? 'check' : 'alert'} />
      <span>{status.ok ? tr('YAML 有效 · {0} 条工作流', status.count) : status.message}</span>
      <code>.leaf/workflows.yaml</code>
    </div>
  </div>
}

const traceNodeIcon: Record<AgentTraceNode['kind'], string> = {
  thought: 'sparkles',
  command: 'terminal',
  file: 'file',
  mcp: 'network',
  tool: 'bolt',
  approval: 'alert',
  result: 'check',
}

function renderRichLine(text: string) {
  const parts = text.split(/(https?:\/\/[^\s)）\]】]+)/g)
  return parts.map((part, i) => {
    if (!/^https?:\/\//.test(part)) return part
    const pr = /^https?:\/\/github\.com\/[^/]+\/([^/]+)\/pull\/(\d+)/.exec(part)
    const label = pr ? `${pr[1]}#${pr[2]} ↗` : part.replace(/^https?:\/\//, '').slice(0, 38) + ' ↗'
    return <a key={i} className="wf-result-link" href={part} target="_blank" rel="noreferrer">{label}</a>
  })
}

function ReadableResultCard({text, outcome}: {text: string; outcome: TraceOutcome}) {
  const lines = text.split(/\r?\n/)
    .map(l => l.trim())
    .filter(l => l && !/^[─━═\-│├┼]+$/.test(l) && !/^\[\d+\]:\s/.test(l))
  const isTableLine = (l: string) => l.includes('│')
  const readableLines = lines.filter(l => !isTableLine(l))

  return <div className="wf-result-card" data-verdict={outcome.verdict}>
    <div className="wf-result-banner" data-verdict={outcome.verdict}>
      <span className="wf-result-badge" data-verdict={outcome.verdict}>
        <Icon name={outcome.verdict === 'ok' ? 'check' : 'alert'} />
        <span>{outcome.badge}</span>
      </span>
      <p className="wf-result-headline">{outcome.headline}</p>
    </div>
    {readableLines.length > 0 && (
      <div className="wf-result-lines">
        {readableLines.map((line, i) => {
          const clean = line.replace(/\*\*(.+?)\*\*/g, '$1')
          if (/^\d+\.\s+/.test(clean) && !clean.includes('http')) {
            return <h5 key={i} className="wf-result-heading">{clean}</h5>
          }
          if (/^[•\-*]\s+/.test(clean)) {
            return <div key={i} className="wf-result-bullet"><i /><span>{renderRichLine(clean.replace(/^[•\-*]\s+/, ''))}</span></div>
          }
          if (/^(?:结论|总结|结果|Summary|Conclusion)[:：]/i.test(clean)) return null
          return <p key={i} className="wf-result-para">{renderRichLine(clean)}</p>
        })}
      </div>
    )}
  </div>
}

function AgentTraceTree({nodes, outcome, running, modal}: {nodes: AgentTraceNode[]; outcome: TraceOutcome; running: boolean; modal?: boolean}) {
  if (!nodes.length) {
    return <div className="wf-atree-empty">
      {running ? tr('正在启动智能体，等待执行步骤…') : tr('本次执行未捕获到步骤 Trace')}
    </div>
  }
  return <ol className={modal ? 'wf-atree wf-atree-modal' : 'wf-atree'}>
    {nodes.map((node, i) => {
      const hasBody = !!(node.detail || node.children?.length)
      const defaultOpen = node.kind === 'result' || node.kind === 'approval' || (modal && i === nodes.length - 1)
      return <li key={node.id} className="wf-atree-item" data-kind={node.kind}>
        <span className="wf-atree-rail" aria-hidden="true">
          <span className="wf-atree-node"><Icon name={traceNodeIcon[node.kind]} /></span>
          {(i < nodes.length - 1 || running) && <i className="wf-atree-stem" />}
        </span>
        {hasBody ? (
          <details className="wf-atree-branch" open={defaultOpen}>
            <summary>
              <Icon name="right" />
              <b>{node.title}</b>
              {node.meta && <span className="wf-atree-meta">{node.meta}</span>}
            </summary>
            {node.children && node.children.length > 0 && (
              <ul className="wf-atree-children">
                {node.children.map((child, ci) => <li key={ci}><code>{child}</code></li>)}
              </ul>
            )}
            {node.detail && (
              node.kind === 'result'
                ? <ReadableResultCard text={node.detail} outcome={outcome} />
                : <pre className="wf-atree-detail">{node.detail}</pre>
            )}
          </details>
        ) : (
          <div className="wf-atree-leaf">
            <b>{node.title}</b>
            {node.meta && <span className="wf-atree-meta">{node.meta}</span>}
          </div>
        )}
      </li>
    })}
    {running && outcome.verdict === 'running' && (
      <li className="wf-atree-item" data-kind="running">
        <span className="wf-atree-rail" aria-hidden="true">
          <span className="wf-atree-node"><i className="wf-live-dot" data-status="running" /></span>
        </span>
        <div className="wf-atree-leaf wf-atree-pending">{tr('正在执行下一步…')}</div>
      </li>
    )}
  </ol>
}

function TraceConsole({record}: {record: WorkflowRecord}) {
  const isBlockedLive = record.status === 'blocked' && !!record.terminal && !record.finished_at
  const isRunning = record.status === 'running' || isBlockedLive
  const logRef = useRef<HTMLPreElement>(null)
  const [viewMode, setViewMode] = useState<'tree' | 'raw'>('tree')
  const [copied, setCopied] = useState(false)
  const [expanded, setExpanded] = useState(false)
  const [stopping, setStopping] = useState(false)
  const traceNodes = useMemo(() => parseAgentTrace(record.output, record.action.prompt), [record.output, record.action.prompt])
  const outcome = useMemo(() => extractTraceOutcome(record), [record])

  useEffect(() => {
    const el = logRef.current
    if (el && isRunning) el.scrollTop = el.scrollHeight
  }, [record.output, isRunning])

  useEffect(() => {
    if (!expanded) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setExpanded(false) }
    }
    window.addEventListener('keydown', onKey, true)
    return () => window.removeEventListener('keydown', onKey, true)
  }, [expanded])

  const copyOut = async () => {
    if (!record.output) return
    try {
      await copyText(record.output)
      setCopied(true)
      window.setTimeout(() => setCopied(false), 1500)
    } catch {}
  }

  const stopRun = async () => {
    if (!record.terminal || stopping) return
    setStopping(true)
    try { await agentApi.killHerdr(record.terminal) } catch {}
    finally { setStopping(false) }
  }

  const approvalInfo = useMemo(() => (isBlockedLive ? parseApprovalPrompt(record.output) : null), [isBlockedLive, record.output])

  const renderApprovalBar = () => isBlockedLive && record.terminal && approvalInfo ? (
    <div className="wf-trace-approve" role="alert">
      <div className="wf-trace-approve-msg">
        <Icon name="alert" />
        <div>
          <strong>{approvalInfo.title}</strong>
          <span>{approvalInfo.selected ? tr('批准后将确认：{0}', approvalInfo.selected) : approvalInfo.question}</span>
        </div>
      </div>
      {approvalInfo.subject && <pre className="wf-trace-approve-code">{approvalInfo.subject}</pre>}
      <div className="wf-trace-approve-actions">
        <WorkflowApprovalButtons terminal={record.terminal} signature={approvalInfo.signature} />
        <button type="button" className="plain-button" onClick={() => void agentApi.focusHerdr(record.terminal!, 'focus').catch(() => {})}>
          <Icon name="terminal" /><span>{tr('打开终端')}</span>
        </button>
      </div>
    </div>
  ) : null

  return <>
    <div className="wf-trace-console" data-running={record.status === 'running'}>
      <div className="wf-trace-console-head">
        <span className="wf-trace-console-title">
          <i className="wf-live-dot" data-status={record.status} />
          <span>{record.status === 'paused' ? tr('执行已暂停') : isBlockedLive ? tr('等待终端确认') : isRunning ? tr('实时执行 Trace') : tr('执行 Trace')}</span>
          {traceNodes.length > 0 && <small>{tr('{0} 步', traceNodes.length)}</small>}
        </span>
        <div className="wf-trace-console-tools">
          <div className="wf-trace-mode" role="tablist" aria-label={tr('Trace 视图')}>
            <button type="button" role="tab" aria-selected={viewMode === 'tree'} onClick={() => setViewMode('tree')}>{tr('树状')}</button>
            <button type="button" role="tab" aria-selected={viewMode === 'raw'} onClick={() => setViewMode('raw')}>{tr('原文')}</button>
          </div>
          {record.output && (
            <button type="button" className="icon-button" title={copied ? tr('已复制') : tr('复制 Trace')} aria-label={tr('复制 Trace')}
              onClick={() => void copyOut()}><Icon name={copied ? 'check' : 'copy'} /></button>
          )}
          <button type="button" className="icon-button" title={tr('放大查看 Trace')} aria-label={tr('放大查看 Trace')}
            onClick={() => setExpanded(true)}><Icon name="expand" /></button>
          {record.terminal && (
            <button type="button" className="icon-button" title={tr('在 Herdr 终端中查看')} aria-label={tr('在 Herdr 终端中查看')}
              onClick={() => void agentApi.focusHerdr(record.terminal!, 'focus').catch(() => {})}><Icon name="terminal" /></button>
          )}
          {isRunning && record.terminal && (
            <button type="button" className="icon-button wf-trace-stop" disabled={stopping} title={tr('停止执行')} aria-label={tr('停止执行')}
              onClick={() => void stopRun()}><Icon name="stop" /></button>
          )}
        </div>
      </div>
      {viewMode === 'tree' ? (
        <div className="wf-atree-scroll">
          <AgentTraceTree nodes={traceNodes} outcome={outcome} running={isRunning} />
        </div>
      ) : (
        <pre ref={logRef} className="wf-trace-log">
          {record.output || (isRunning ? tr('正在启动智能体，等待实时输出…') : tr('本次执行未捕获到终端输出'))}
        </pre>
      )}
      {renderApprovalBar()}
    </div>

    {expanded && createPortal(
      <div className="wf-prompt-scrim" role="dialog" aria-modal="true" aria-label={tr('执行 Trace 详情')}
        onMouseDown={e => { if (e.target === e.currentTarget) setExpanded(false) }}>
        <div className="wf-prompt-modal wf-trace-modal">
          <header className="wf-prompt-modal-head">
            <div className="wf-prompt-title">
              <i className="wf-live-dot" data-status={record.status} />
              <div>
                <strong>{record.workflow_id} · {isRunning ? tr('实时执行 Trace') : tr('执行 Trace')}</strong>
                <small>{[record.target, record.terminal].filter(Boolean).join(' · ')}</small>
              </div>
            </div>
            <div className="wf-prompt-tools">
              <div className="wf-trace-mode" role="tablist" aria-label={tr('Trace 视图')}>
                <button type="button" role="tab" aria-selected={viewMode === 'tree'} onClick={() => setViewMode('tree')}>{tr('树状')}</button>
                <button type="button" role="tab" aria-selected={viewMode === 'raw'} onClick={() => setViewMode('raw')}>{tr('原文')}</button>
              </div>
              {record.terminal && (
                <button type="button" className="plain-button"
                  onClick={() => void agentApi.focusHerdr(record.terminal!, 'focus').catch(() => {})}>
                  <Icon name="terminal" /><span>{tr('打开终端')}</span>
                </button>
              )}
              {isRunning && record.terminal && (
                <button type="button" className="plain-button wf-trace-stop" disabled={stopping} onClick={() => void stopRun()}>
                  <Icon name="stop" /><span>{tr('停止')}</span>
                </button>
              )}
              <button type="button" className="plain-button" disabled={!record.output} onClick={() => void copyOut()}>
                <Icon name={copied ? 'check' : 'copy'} /><span>{copied ? tr('已复制') : tr('复制')}</span>
              </button>
              <button type="button" className="primary-button" onClick={() => setExpanded(false)}>
                <Icon name="check" /><span>{tr('关闭')}</span>
              </button>
            </div>
          </header>
          {viewMode === 'tree' ? (
            <div className="wf-atree-modal-scroll">
              <AgentTraceTree nodes={traceNodes} outcome={outcome} running={isRunning} modal />
            </div>
          ) : (
            <pre className="wf-trace-modal-log">
              {record.output || (isRunning ? tr('正在启动智能体，等待实时输出…') : tr('本次执行未捕获到终端输出'))}
            </pre>
          )}
          {renderApprovalBar()}
        </div>
      </div>,
      document.body,
    )}
  </>
}

function TraceSpanRow({record: r, labels, locate}: {record: WorkflowRecord; labels: Record<string, string>; locate?: LocateAction}) {
  const a = r.action, kind = a.type as Block, jump = locate?.(r)
  const isBlockedLive = r.status === 'blocked' && !!r.terminal && !r.finished_at
  const isRunning = r.status === 'running' || isBlockedLive
  const [tick, setTick] = useState(() => Date.now())
  useEffect(() => {
    if (!isRunning) return
    const id = window.setInterval(() => setTick(Date.now()), 1000)
    return () => window.clearInterval(id)
  }, [isRunning])
  const elapsedMs = isRunning ? Math.max(0, tick - new Date(r.time).getTime()) : r.duration_ms
  const durLabel = formatDuration(elapsedMs)
  const isAgentPrompt = a.type === 'agent_prompt'
  const detail = a.type === 'scaffold' ? r.target || a.title : a.field ? `${a.field} = ${a.value}` : isAgentPrompt ? '' : (a.prompt || a.command)
  const hasTraceConsole = isAgentPrompt && (isRunning || !!r.output || !!r.terminal)

  return <div className="wf-span" data-running={isRunning}>
    <div className="wf-span-meta">
      {jump ? <button type="button" className="wf-span-link" title={tr('在画布上定位')} onClick={jump}><b>{r.workflow_id}</b></button>
        : <b>{r.workflow_id}</b>}
      {durLabel && <span className="wf-span-dur">{durLabel}</span>}
      <span data-status={r.status}>{isRunning && <i className="wf-live-dot" data-status={r.status} />}{isBlockedLive ? tr('等待确认') : (labels[r.status] || r.status)}</span>
    </div>
    <div className="wf-span-head">
      <strong data-kind={kind}><Icon name={blockIcon[kind]} />{blockLabel(kind) || a.type}</strong>
      {r.target && r.target !== r.path && r.target !== detail && <span className="wf-span-target">{r.target}</span>}
    </div>
    {detail && <span className="wf-span-detail">{detail}</span>}
    {hasTraceConsole && <TraceConsole record={r} />}
    {isAgentPrompt && a.prompt && (
      <details className="wf-span-prompt">
        <summary>
          <Icon name="right" />
          <span>{tr('查看提示词')}</span>
          <small>{tr('{0} 字', a.prompt.length)}</small>
        </summary>
        <pre>{a.prompt}</pre>
      </details>
    )}
    {r.error && <span className="inline-error">{r.error}</span>}
  </div>
}

function Trace({trace, newest, locate}: {trace: WorkflowTrace; newest: boolean; locate?: LocateAction}) {
  const [open, setOpen] = useState(newest || trace.running > 0 || trace.failed > 0 || trace.blocked > 0)
  useEffect(() => {
    if (trace.running > 0) setOpen(true)
  }, [trace.running])
  const labels: Record<string, string> = {running: tr('执行中'), paused: tr('执行已暂停'), applied: tr('已完成'), planned: tr('计划执行'), hint: tr('提示'), failed: tr('失败'), blocked: tr('已阻止')}
  const triggerText = trace.trigger === 'created'
    ? tr('新建时')
    : trace.trigger.startsWith('manual:') ? tr('手动立即执行')
    : trace.trigger.startsWith('schedule: ')
      ? describeCron(trace.trigger.slice('schedule: '.length))
      : trace.trigger
  function tree(spans: TraceSpan[]) {
    return <ul>{spans.map(({record: r, children}, i) => (
      <li key={r.id || i}>
        <TraceSpanRow record={r} labels={labels} locate={locate} />
        {children.length > 0 && tree(children)}
      </li>
    ))}</ul>
  }
  return <details className="wf-trace" data-running={trace.running > 0} open={open} onToggle={e => setOpen(e.currentTarget.open)}>
    <summary>
      <Icon name="right" /><b>{trace.path}</b>
      <time dateTime={trace.time}>{new Date(trace.time).toTimeString().slice(0, 8)}</time>
      <span className="wf-trace-meta">
        {triggerText && <span>{triggerText}</span>}
        <span>{tr('{0} 步', trace.total)}</span>
        {trace.running > 0 && <span data-status="running"><i className="wf-live-dot" data-status="running" />{labels.running}</span>}
        {trace.failed > 0 && <span data-status="failed">{labels.failed} {trace.failed}</span>}
        {trace.blocked > 0 && <span data-status="blocked">{labels.blocked} {trace.blocked}</span>}
      </span>
    </summary>
    {open && tree(trace.roots)}
  </details>
}

function Activity({traces, locate}: {traces: WorkflowTrace[]; locate?: LocateAction}) {
  return <div className="wf-traces">{traces.map((trace, i) =>
    <Trace key={trace.causation_id} trace={trace} newest={i === 0} locate={locate} />)}</div>
}

function Simulation({flow, plan, run, runNow, dirty, busy, reset, locate}: {
  flow: Flow; plan: WorkflowPlan | null; run: (event: WorkflowSimulation) => void; runNow: () => void; dirty: boolean; busy: boolean; reset: () => void; locate?: LocateAction
}) {
  const {nodes, schema} = useDesk()
  const t = flow.trigger, isSchedule = t.type === 'schedule', field = t.field || 'status', opts = values(schema, t.entity || '', field)
  const [path, setPath] = useState(''), [from, setFrom] = useState(t.from || ''), [to, setTo] = useState(t.to || '')
  const paths = nodes.filter(n => n.node_type === t.entity).map(n => n.path)
  return <section className="wf-inspector">
    <div className="wf-inspect-head">
      <span className="wf-node-badge neutral"><Icon name={isSchedule ? 'clock' : 'play'} /></span>
      <div>
        <h3>{tr('模拟运行')}</h3>
        <small>{isSchedule ? `${tr('定时执行')} · ${describeCron(t.cron)}` : `${t.entity} · ${t.type === 'created' ? tr('新建时') : field}`}</small>
      </div>
    </div>
    <p className="wf-hint">{isSchedule ? tr('预览定时触发时的提示词与派发目标，或立即执行一次已保存的定时工作流。') : tr('使用当前草稿，只预览本次事件的动作，不写入笔记。')}</p>
    <div className="wf-section">
      {!isSchedule && <>
        <Field label={tr('触发笔记')} options={paths} empty={tr('模拟笔记')} value={path} set={p => { setPath(p); reset() }} />
        {t.type !== 'created' && <div className="wf-field-grid">
          <Field label={tr('原值')} options={opts} empty={path ? tr('当前值') : tr('空值')} value={from} set={v => { setFrom(v); reset() }} />
          <Field label={tr('新值')} options={opts} value={to} set={v => { setTo(v); reset() }} />
        </div>}
        {flow.guard?.relation && !path && <div className="wf-notice"><Icon name="alert" /><span>{tr('请选择真实笔记来检查关系。')}</span></div>}
      </>}
      <div className={isSchedule ? 'wf-field-grid' : undefined}>
        <button className="primary-button wf-run-btn" disabled={busy || (!isSchedule && t.type !== 'created' && !to)}
          onClick={() => run(isSchedule ? {type: 'schedule', workflow_id: flow.id} : {...t, path, from, to})}>
          <Icon name="play" />{isSchedule ? tr('模拟预览') : tr('运行测试')}
        </button>
        {isSchedule && (
          <button className="plain-button wf-run-btn" disabled={busy || dirty} title={dirty ? tr('请先保存后再立即执行') : tr('立即派发执行该定时工作流')}
            onClick={runNow}>
            <Icon name="bolt" />{tr('立即执行')}
          </button>
        )}
      </div>
    </div>
    {plan && <div className="wf-section" role="status">
      <div className="wf-sim-summary" data-matched={plan.matched.length > 0}>
        <Icon name={plan.matched.length ? 'check' : 'alert'} />
        <div>
          <h4>{plan.matched.length ? tr('匹配的工作流') : tr('没有匹配的工作流')}</h4>
          {!plan.matched.length && <p>{tr('请检查启用状态、属性变化和条件。')}</p>}
        </div>
      </div>
      <Activity traces={buildTraces(plan.actions)} locate={locate} />
    </div>}
  </section>
}

export function WorkflowDesigner({focused, minimized, focusRequest, onFocus, onMinimize, onOpenNote, onDirtyChange, close}: {
  focused: boolean
  minimized: boolean
  focusRequest?: WorkflowFocusRequest
  onFocus: () => void
  onMinimize: () => void
  onOpenNote?: (path: string) => void
  onDirtyChange: (dirty: boolean) => void
  close: () => void
}) {
  const {root, schema, revision} = useDesk()
  const rootRef = useWorkflowRoot(root)
  const winRef = useRef<HTMLDivElement>(null)
  const [frame, setFrame] = useState<WindowFrame>(() => initialWindowFrame())
  const [maximized, setMaximized] = useState(false)
  const [windowAction, setWindowAction] = useState<'drag' | 'resize' | null>(null)
  const [leftOpen, setLeftOpen] = useState(() => initialWindowFrame().w >= 760)
  const [rightOpen, setRightOpen] = useState(true)
  const [rightWidth, setRightWidth] = useState<number>()
  const frameRef = useRef(frame)
  frameRef.current = frame
  const winDrag = useRef<{kind: 'drag' | 'resize'; edge?: ResizeEdge; atX: number; atY: number; base: WindowFrame; current: WindowFrame} | null>(null)
  const splitDrag = useRef<{atX: number; baseW: number} | null>(null)

  const [view, setView] = useState<WorkflowView>()
  useWorkflowApprovalRecords('designer', view?.recent)
  const [draft, setDraft] = useState<Draft>({workflows: []})
  const [past, setPast] = useState<Draft[]>([])
  const [future, setFuture] = useState<Draft[]>([])
  const [index, setIndex] = useState(0), [selected, setSelected] = useState<Selection>(null)
  const [canvasKey, setCanvasKey] = useState(0)
  const [source, setSource] = useState('')
  const [viewMode, setViewMode] = useState<'canvas' | 'runs' | 'yaml'>(() => focusRequest?.panel === 'activity' ? 'runs' : 'canvas')
  const raw = viewMode === 'yaml'
  const [panel, setPanel] = useState<'inspect' | 'simulate' | 'ai'>('inspect')
  const [plan, setPlan] = useState<WorkflowPlan | null>(null), [busy, setBusy] = useState(false)
  const [dirty, setDirty] = useState(false), [error, setError] = useState(''), [saved, setSaved] = useState(false)
  const editVersion = useRef(0)
  const renderedVersion = editVersion.current
  useLayoutEffect(() => onDirtyChange(dirty), [dirty, renderedVersion, onDirtyChange])
  useLayoutEffect(() => () => onDirtyChange(false), [onDirtyChange])
  const [synced, setSynced] = useState(false), [externalUpdate, setExternalUpdate] = useState<WorkflowView | null>(null)
  const [copiedPrompt, setCopiedPrompt] = useState(false)
  const [confirm, setConfirm] = useState<'delete' | 'discard' | null>(null)
  const [pendingRunJob, setPendingRunJob] = useState<{root: string; job: ScheduledJob} | null>(null)
  const [launchedRunId, setLaunchedRunId] = useState<string>()
  const flow = draft.workflows[index]
  const runs = useMemo(() => buildTraces(view?.recent ?? []).map(describeRun)
    .sort((a, b) => b.rank - a.rank || Date.parse(b.trace.time) - Date.parse(a.trace.time)), [view?.recent])
  const alertCount = runs.filter(r => r.alert).length
  const scheduled = view?.scheduled ?? []
  const workflowNames = useMemo(() => new Map(draft.workflows.map(w => [w.id, w.name || w.id])), [draft.workflows])
  const workflowRecords = useMemo(() => new Map(draft.workflows.filter(w => w.record?.note).map(w => [w.id, w.record!.note!])), [draft.workflows])
  const liveStatus = useMemo(() => liveRunIndicator(view?.recent ?? []), [view?.recent])
  const latestRecord = runs[0]?.main
  const latestOutcome = latestRecord?.acknowledged ? null : runs[0]?.outcome

  const handledFocus = useRef<number | undefined>(undefined)
  const ready = !!view && !busy
  useEffect(() => {
    if (!ready || !focusRequest || handledFocus.current === focusRequest.seq) return
    handledFocus.current = focusRequest.seq
    const {panel, workflowId} = focusRequest
    const next = panel === 'activity' ? 'runs' : panel === 'inspect' ? 'canvas' : viewMode
    if (switchMode(next, {workflowId}) && panel === 'inspect') {
      setRightOpen(true); setPanel('inspect')
    }
  }, [focusRequest?.seq, ready])

  useEffect(() => {
    const parent = winRef.current?.parentElement
    if (!parent) return
    const sync = () => {
      if (parent.clientWidth > 0 && parent.clientHeight > 0) {
        setFrame(prev => clampWindowFrame(prev, parent.clientWidth, parent.clientHeight))
      }
    }
    sync()
    const obs = new ResizeObserver(sync)
    obs.observe(parent)
    return () => obs.disconnect()
  }, [])

  function beginWindowMove(e: PointerEvent<HTMLElement>) {
    if (e.button !== 0 || (e.target as HTMLElement).closest('button,input,select,a,[role="tab"]')) return
    e.preventDefault()
    const area = boundsOf(winRef.current)
    let base = frameRef.current
    if (maximized) {
      const parentRect = winRef.current?.parentElement?.getBoundingClientRect()
      const localX = parentRect ? e.clientX - parentRect.left : e.clientX
      const localY = parentRect ? e.clientY - parentRect.top : e.clientY
      const restored = clampWindowFrame({...base, x: Math.round(localX - base.w / 2), y: Math.max(6, Math.round(localY - 22))}, area.w, area.h)
      base = restored
      setMaximized(false)
      setFrame(restored)
    }
    e.currentTarget.setPointerCapture(e.pointerId)
    winDrag.current = {kind: 'drag', atX: e.clientX, atY: e.clientY, base, current: base}
    setWindowAction('drag')
  }

  function beginWindowResize(e: PointerEvent<HTMLElement>, edge: ResizeEdge) {
    if (e.button !== 0) return
    e.stopPropagation()
    e.preventDefault()
    const area = boundsOf(winRef.current)
    const base = maximized ? {x: 10, y: 10, w: area.w - 20, h: area.h - 20} : frameRef.current
    if (maximized) { setMaximized(false); setFrame(base) }
    e.currentTarget.setPointerCapture(e.pointerId)
    winDrag.current = {kind: 'resize', edge, atX: e.clientX, atY: e.clientY, base, current: base}
    setWindowAction('resize')
  }

  function onWindowPointerMove(e: PointerEvent<HTMLElement>) {
    const d = winDrag.current
    if (!d) return
    const area = boundsOf(winRef.current)
    const dx = e.clientX - d.atX, dy = e.clientY - d.atY
    const next = d.kind === 'drag'
      ? dragWindowFrame(d.base, dx, dy, area.w, area.h)
      : resizeWindowFrame(d.base, d.edge!, dx, dy, area.w, area.h)
    d.current = next
    setFrame(next)
  }

  function endWindowPointer() {
    const d = winDrag.current
    if (!d) return
    winDrag.current = null
    setWindowAction(null)
    persistWindowFrame(d.current)
  }

  function toggleAIChat() {
    if (!switchMode('canvas')) return
    if (rightOpen && panel === 'ai' && viewMode === 'canvas') {
      setPanel('inspect')
    } else {
      setRightOpen(true)
      setPanel('ai')
    }
  }

  function beginSplitResize(e: PointerEvent<HTMLDivElement>) {
    if (e.button !== 0) return
    e.stopPropagation()
    e.preventDefault()
    const aside = e.currentTarget.parentElement!
    e.currentTarget.setPointerCapture(e.pointerId)
    splitDrag.current = {atX: e.clientX, baseW: aside.offsetWidth}
  }
  function onSplitResize(e: PointerEvent<HTMLDivElement>) {
    const d = splitDrag.current
    if (!d) return
    const maxW = Math.max(280, Math.min(620, Math.round(frameRef.current.w * 0.56)))
    setRightWidth(Math.round(Math.max(240, Math.min(maxW, d.baseW + (d.atX - e.clientX)))))
  }
  function endSplitResize() { splitDrag.current = null }

  async function copyAIPrompt() {
    const prompt = buildWorkflowAIPrompt({root, schema, flow, error})
    try {
      await copyText(prompt)
      setCopiedPrompt(true)
      window.setTimeout(() => setCopiedPrompt(false), 1800)
    } catch (e) { setError(errorText(e)) }
  }

  function showWorkflow(i: number, replaced = false) {
    if (i !== index || replaced) setCanvasKey(k => k + 1)
    setIndex(i); setSelected(null); setPlan(null)
  }
  function load(v: WorkflowView, fromExternal = false) {
    setConfirm(null); setExternalUpdate(null); setView(v); setSource(v.yaml || 'workflows: []\n'); setError(v.error || '')
    setPast([]); setFuture([])
    if (fromExternal) {
      setSynced(true)
      window.setTimeout(() => setSynced(false), 2600)
    }
    if (v.error) { switchMode('yaml', {fromLoad: true}); return }
    setDraft({max_depth: v.max_depth, workflows: v.workflows.map(toFlow)})
    const i = Math.max(0, Math.min(index, v.workflows.length - 1))
    showWorkflow(i, flow?.id !== v.workflows[i]?.id || fromExternal)
    setDirty(false)
  }
  function updateMetadata(v: WorkflowView) {
    setView(current => current && {...current, recent: v.recent, scheduled: v.scheduled})
  }
  // The button retains the callback from the render that started its save.
  function scheduleSaved(v: WorkflowView) {
    if (dirty || editVersion.current !== renderedVersion) {
      updateMetadata(v)
      setExternalUpdate(v)
    } else load(v)
  }
  const refresh = useEffectEvent((v: WorkflowView) => {
    if (!view) { load(v); return }
    const changed = v.content_hash !== view.content_hash || v.error !== view.error
    const editing = dirty || editVersion.current !== renderedVersion
    if (changed && !editing && !busy) load(v, true)
    else {
      if (changed && editing) setExternalUpdate(v)
      updateMetadata(v)
    }
  })
  useEffect(() => {
    const ctl = new AbortController()
    workflowApi.load(root, ctl.signal).then(v => { if (!ctl.signal.aborted) refresh(v) }).catch(e => { if (!ctl.signal.aborted) setError(errorText(e)) })
    return () => ctl.abort()
  }, [root, revision])

  useEffect(() => {
    if (!liveStatus) return
    let active = true
    const timer = window.setInterval(() => {
      const ctl = new AbortController()
      workflowApi.load(root, ctl.signal).then(v => { if (active) refresh(v) }).catch(() => {})
    }, 1500)
    return () => { active = false; window.clearInterval(timer) }
  }, [root, liveStatus])

  function modified() {
    editVersion.current++
    setDirty(true); setSaved(false); setSynced(false); setPlan(null); setError('')
  }
  function edit(next: Draft) {
    setPast(prev => [...prev.slice(-49), draft])
    setFuture([])
    modified()
    setDraft(next)
    setSource('')
  }
  function undo() {
    if (!past.length || raw || busy) return
    const prev = past[past.length - 1]
    setPast(p => p.slice(0, -1))
    setFuture(f => [draft, ...f.slice(0, 49)])
    setDraft(prev); setSource(''); modified()
    setIndex(i => Math.max(0, Math.min(i, prev.workflows.length - 1)))
    setSelected(null)
  }
  function redo() {
    if (!future.length || raw || busy) return
    const [next, ...rest] = future
    setFuture(rest)
    setPast(p => [...p.slice(-49), draft])
    setDraft(next); setSource(''); modified()
    setIndex(i => Math.max(0, Math.min(i, next.workflows.length - 1)))
    setSelected(null)
  }
  function change(next: Flow) { edit({...draft, workflows: draft.workflows.map((w, i) => i === index ? next : w)}) }
  function select(s: Selection) {
    setSelected(s)
    if (panel !== 'ai') setPanel('inspect')
    if (s && !rightOpen) setRightOpen(true)
  }
  function choose(i: number) { showWorkflow(i); if (panel !== 'ai') setPanel('inspect') }
  function locate(record: WorkflowRecord) {
    const i = draft.workflows.findIndex(w => w.id === record.workflow_id)
    if (i < 0) return
    return () => {
      showWorkflow(i, true)
      select(draft.workflows[i].actions.find(a => a.id === record.action.id)?.id ?? null)
    }
  }
  function create() {
    const id = freshID('workflow', draft.workflows.map(w => w.id))
    const rule = toFlow({id, name: tr('新工作流') + ' ' + id.split('-')[1], enabled: true, trigger: {entity: ''}, actions: []})
    edit({...draft, workflows: [...draft.workflows, rule]}); choose(draft.workflows.length)
  }
  function duplicate(targetIndex = index) {
    const item = draft.workflows[targetIndex]
    if (!item) return
    const copy = duplicateFlow(item, draft.workflows.map(w => w.id))
    const next = [...draft.workflows]
    next.splice(targetIndex + 1, 0, copy)
    edit({...draft, workflows: next})
    choose(targetIndex + 1)
  }
  function addScheduleTrigger() {
    if (!flow) return
    const edges = flow.ui.edges.filter(e => e.to !== 'guard').map(e => e.from === 'guard' ? {...e, from: 'trigger'} : e)
    for (const a of flow.actions) if (!edges.some(e => e.to === a.id)) edges.push({from: 'trigger', to: a.id})
    const positions = copyPositions(flow.ui.positions)
    delete positions.guard
    const next: Flow = {
      ...flow,
      trigger: {type: 'schedule', cron: flow.trigger.cron || '0 9 * * 1-5'},
      guard: undefined,
      ui: {edges, positions},
    }
    if (!positions.trigger) next.ui.positions = placeBlock(next, 'trigger')
    change(next); select('trigger')
  }

  function add(kind: Block, position?: Position, fromNode?: string) {
    if (!flow || (kind === 'trigger' && hasTrigger(flow)) || (kind === 'guard' && (flow.guard || flow.trigger.type === 'schedule'))) return
    if (flow.trigger.type === 'schedule' && (kind === 'scaffold' || kind === 'set_property')) return
    const next = {...flow}
    let id: string = kind
    let edges = flow.ui.edges.slice()
    const entity = flow.trigger.entity || entities(schema)[0]
    if (kind === 'trigger') {
      next.trigger = {entity, type: values(schema, entity, 'status').length ? 'transition' : 'created'}
      const children = flow.guard ? ['guard'] : flow.actions.map(a => a.id)
      for (const to of children) if (!edges.some(e => e.to === to)) edges.push({from: 'trigger', to})
    } else if (kind === 'guard') {
      next.guard = {type: 'property', field: 'status', value: flow.trigger.to || values(schema, entity, 'status')[0] || ''}
      edges = edges.map(e => e.from === 'trigger' ? {...e, from: 'guard'} : e)
      edges.unshift({from: 'trigger', to: 'guard'})
    } else {
      id = freshID('action', ids(flow))
      const child = entities(schema).find(e => relations(schema, e, entity).length && e !== entity) || entity
      const props = kind === 'agent_prompt'
        ? {prompt: flow.trigger.type === 'schedule' ? tr('请整理 {{date}} 的项目进展与待办事项。') : tr('请检查 {{path}} 并列出下一步。')}
        : kind === 'scaffold' ? {entity: child, relation: relations(schema, child, entity)[0], title: '{{title}} - ' + child}
          : {field: 'status', value: values(schema, entity, 'status').find(v => v !== flow.trigger.to) || ''}
      next.actions = [...flow.actions, {type: kind, id, ...props}]
      const from = fromNode ?? (typeof selected === 'string' && selected !== 'trigger' ? selected : start(flow))
      edges.push({from, to: id})
    }
    next.ui = {edges, positions: flow.ui.positions}
    next.ui.positions = placeBlock(next, id, position)
    change(next); select(id)
  }
  function remove() {
    if (!flow || busy) return
    if (typeof selected === 'string') change(removeNode(flow, selected))
    else if (selected) change({...flow, ui: {...flow.ui, edges: flow.ui.edges.filter(e => e !== selected)}})
    else setConfirm('delete')
    select(null)
  }
  function accept() {
    if (confirm === 'discard') return close()
    edit({...draft, workflows: draft.workflows.filter((_, i) => i !== index)})
    showWorkflow(Math.max(0, index - 1), true); setConfirm(null)
  }
  const yaml = () => viewMode === 'yaml' ? source : source || writeDraft(draft)
  function switchMode(next: typeof viewMode, {workflowId, fromLoad}: {workflowId?: string; fromLoad?: boolean} = {}) {
    if (!ready && !fromLoad) return false
    try {
      const leavingYaml = raw && next !== 'yaml'
      const doc = leavingYaml ? readDraft(source) : draft
      if (leavingYaml) setDraft(doc)
      // Resolve external selections against the just-parsed draft, even after a reorder.
      const target = workflowId ? doc.workflows.findIndex(w => w.id === workflowId) : -1
      if (target >= 0) showWorkflow(target, true)
      else if (leavingYaml) showWorkflow(Math.max(0, Math.min(index, doc.workflows.length - 1)))
      if (next === viewMode) return true
      if (!fromLoad) {
        if (next === 'yaml') setSource(yaml())
        setError('')
      }
      setViewMode(next)
      if (next === 'canvas') setPanel('inspect')
      return true
    } catch (e) { setError(errorText(e)); return false }
  }
  async function save() {
    const targetRoot = root
    if (busy || !view || !dirty || rootRef.current !== targetRoot) return
    setBusy(true); setError('')
    try {
      if (raw) readDraft(source)
      const ver = editVersion.current
      const result = await workflowApi.save({root: targetRoot, expected_hash: view.content_hash, yaml: yaml()})
      if (rootRef.current !== targetRoot) return
      if (editVersion.current !== ver) {
        // The expanded prompt can still be edited while the canvas is inert.
        setView(result)
        setExternalUpdate(v => v?.content_hash === result.content_hash ? null : v)
        return
      }
      load(result); setSaved(true)
    } catch (e) {
      if (rootRef.current === targetRoot) setError(errorText(e))
    } finally {
      if (rootRef.current === targetRoot) setBusy(false)
    }
  }
  async function simulate(event: WorkflowSimulation) {
    setBusy(true); setPlan(null); setError('')
    try { setPlan(await workflowApi.simulate({...event, root, yaml: yaml()})) }
    catch (e) { setError(errorText(e)) } finally { setBusy(false) }
  }
  async function executeRunNow(workflowID: string, skipNext: boolean, origin: string) {
    const targetRoot = root
    if (!workflowID || busy || dirty || origin !== targetRoot || rootRef.current !== targetRoot) return
    setPendingRunJob(null)
    setBusy(true); setPlan(null); setError('')
    try {
      const res = await workflowApi.run({root: targetRoot, workflow_id: workflowID, skip_next: skipNext})
      if (rootRef.current !== targetRoot) return
      setPlan(res)
      setLaunchedRunId(res.actions?.[0]?.causation_id)
      switchMode('runs')
      const ctl = new AbortController()
      workflowApi.load(targetRoot, ctl.signal).then(v => {
        if (rootRef.current === targetRoot) refresh(v)
      }).catch(() => {})
    } catch (e) {
      if (rootRef.current === targetRoot) setError(errorText(e))
    } finally {
      if (rootRef.current === targetRoot) setBusy(false)
    }
  }
  function runNow(workflowID = flow?.id) {
    if (!workflowID || busy || dirty) return
    const job = scheduled.find(j => j.workflow_id === workflowID)
    if (job && job.enabled && job.next_run) {
      setPendingRunJob({root, job})
      return
    }
    void executeRunNow(workflowID, false, root)
  }
  function dismiss() {
    if (confirm) setConfirm(null)
    else if (!busy && dirty) {
      if (minimized) onFocus()
      setConfirm('discard')
    } else if (!busy) close()
  }

  function renderPaletteBlock(kind: Block) {
    const triggered = !!flow && hasTrigger(flow)
    const isSchedule = flow?.trigger.type === 'schedule'
    const disabled = !flow || (kind === 'trigger' ? triggered : !triggered || (kind === 'guard' && (!!flow.guard || isSchedule)) || (isSchedule && (kind === 'scaffold' || kind === 'set_property')))
    return <button className="wf-block" key={kind} data-kind={kind} disabled={disabled} draggable={!disabled}
      onDragStart={e => { e.dataTransfer.setData('application/x-leaf-workflow', kind); e.dataTransfer.effectAllowed = 'copy' }}
      onClick={() => add(kind)}>
      <span className="wf-node-badge"><Icon name={blockIcon[kind]} /></span>
      <span>{blockLabel(kind)}</span>
    </button>
  }

  const windowStyle = maximized ? undefined : {left: frame.x, top: frame.y, width: frame.w, height: frame.h}

  return <>
    {minimized && <div className="wf-minimized">
      <button className="wf-minimized-open" onClick={onFocus} title={tr('展开工作流设计器')}>
        <Icon name="workflow" />
        <span>{flow?.name || tr('工作流设计器')}</span>
        {dirty && <i className="wf-mini-dot" aria-label={tr('未保存')} />}
      </button>
      <button className="icon-button" title={tr('关闭')} aria-label={tr('关闭')} onClick={dismiss}><Icon name="close" /></button>
    </div>}
    <div ref={winRef} className="wf-window" role="dialog" aria-label={tr('工作流设计器')}
      hidden={minimized}
      data-focused={focused}
      data-maximized={maximized}
      data-moving={!!windowAction}
      style={windowStyle}
      onPointerDownCapture={() => { if (!focused) onFocus() }}>
    <div className="wf-designer" onKeyDown={e => {
      if (confirm) return
      const mod = e.metaKey || e.ctrlKey
      const inField = !!(e.target as HTMLElement).closest('textarea,input,select,.cm-editor')
      if (e.key === 'Escape' && !inField) {
        if (document.querySelector(':popover-open')) return
        e.preventDefault(); dismiss(); return
      }
      if (mod && e.key.toLowerCase() === 's') { e.preventDefault(); void save(); return }
      if (viewMode === 'canvas' && !inField && mod && e.key.toLowerCase() === 'z') {
        e.preventDefault()
        if (e.shiftKey) redo()
        else undo()
        return
      }
      if (viewMode === 'canvas' && !inField && mod && e.key.toLowerCase() === 'y') { e.preventDefault(); redo(); return }
      if (viewMode === 'canvas' && selected && ['Backspace', 'Delete'].includes(e.key) && !inField) { e.preventDefault(); remove() }
    }}>
      <header className="wf-head" inert={!!confirm}
        title={tr('拖动移动窗口 · 双击最大化')}
        onPointerDown={beginWindowMove}
        onPointerMove={onWindowPointerMove}
        onPointerUp={endWindowPointer}
        onLostPointerCapture={endWindowPointer}
        onDoubleClick={e => {
          if (!(e.target as HTMLElement).closest('button,input,select,a,[role="tab"]')) setMaximized(v => !v)
        }}>
        <div className="wf-brand">
          {viewMode === 'canvas' && <button className="icon-button" aria-pressed={leftOpen} title={leftOpen ? tr('收起左侧列表') : tr('展开左侧列表')} aria-label={tr('切换左侧列表')}
            onClick={() => setLeftOpen(v => !v)}><Icon name="menu" /></button>}
          <span className="wf-brand-icon"><Icon name="workflow" /></span>
          <h2>{tr('工作流设计器')}</h2>
          {dirty ? <span className="wf-status-pill" data-state="dirty">{tr('未保存')}</span>
            : synced ? <span className="wf-status-pill" data-state="saved"><Icon name="refresh" />{tr('已从磁盘同步')}</span>
            : saved ? <span className="wf-status-pill" data-state="saved"><Icon name="check" />{tr('已保存')}</span> : null}
        </div>
        <div className="wf-mode-switch" role="tablist" aria-label={tr('编辑模式')}>
          <button role="tab" aria-selected={viewMode === 'canvas'} disabled={!view || busy} onClick={() => switchMode('canvas')}>
            <Icon name="workflow" /><span>{tr('画布')}</span>
          </button>
          <button role="tab" aria-selected={viewMode === 'runs'} disabled={!view || busy} onClick={() => switchMode('runs')}>
            {liveStatus ? <i className="wf-live-dot" data-status={liveStatus} /> : <Icon name="list" />}
            <span>{tr('运行')}</span>
            {alertCount > 0 && <small className="wf-mode-count" title={tr('提醒、警告和异常')}>{alertCount}</small>}
          </button>
          <button role="tab" aria-selected={viewMode === 'yaml'} disabled={!view || busy} onClick={() => switchMode('yaml')}>
            <Icon name="code" /><span>YAML</span>
          </button>
        </div>
        <div className="wf-head-actions">
          <button className="plain-button wf-ai-btn" aria-pressed={viewMode === 'canvas' && rightOpen && panel === 'ai'}
            title={tr('打开设计器内置 AI 对话')} onClick={toggleAIChat}>
            <Icon name="sparkles" /><span>{tr('AI 设计')}</span>
          </button>
          <button className="icon-button" title={copiedPrompt ? tr('已复制 AI 设计提示词') : tr('复制 AI 设计提示词')} aria-label={tr('复制 AI 设计提示词')}
            onClick={() => void copyAIPrompt()}><Icon name={copiedPrompt ? 'check' : 'copy'} /></button>
          {viewMode === 'canvas' && <>
            <i className="divider" />
            <button className="icon-button" disabled={!past.length || busy} title={tr('撤销')} aria-label={tr('撤销')} onClick={undo}><Icon name="undo" /></button>
            <button className="icon-button" disabled={!future.length || busy} title={tr('重做')} aria-label={tr('重做')} onClick={redo}><Icon name="redo" /></button>
            <button className="icon-button" aria-pressed={rightOpen} title={rightOpen ? tr('收起属性栏') : tr('展开属性栏')} aria-label={tr('切换属性栏')}
              onClick={() => setRightOpen(v => !v)}><Icon name="panelRight" /></button>
          </>}
          <i className="divider" />
          <button className="primary-button" disabled={!view || busy || !dirty} onClick={save}><Icon name="check" /><span>{tr('保存')}</span></button>
          <button className="icon-button" title={tr('最小化窗口')} aria-label={tr('最小化窗口')} onClick={onMinimize}><Icon name="minus" /></button>
          <button className="icon-button" title={maximized ? tr('还原窗口大小') : tr('最大化窗口')} aria-label={maximized ? tr('还原窗口大小') : tr('最大化窗口')}
            onClick={() => setMaximized(v => !v)}><Icon name={maximized ? 'shrink' : 'expand'} /></button>
          <button className="icon-button" title={tr('关闭')} aria-label={tr('关闭')} onClick={dismiss}><Icon name="close" /></button>
        </div>
      </header>

      {confirm && <div className="wf-confirm" role="alert">
        <span>{confirm === 'discard' ? tr('放弃未保存的工作流更改？') : tr('删除工作流“{0}”？', flow.name || flow.id)}</span>
        <button className="plain-button" autoFocus onClick={() => setConfirm(null)}>{tr('取消')}</button>
        <button className="plain-button" onClick={accept}>{confirm === 'discard' ? tr('放弃更改') : tr('删除工作流')}</button>
      </div>}
      {externalUpdate && <div className="wf-sync-bar" role="status">
        <Icon name="refresh" />
        <span>{tr('磁盘上的 workflows.yaml 已被外部更新')}</span>
        <button className="plain-button" onClick={() => load(externalUpdate, true)}>{tr('加载最新')}</button>
        <button className="icon-button" title={tr('忽略')} onClick={() => setExternalUpdate(null)}><Icon name="close" /></button>
      </div>}
      {error && <div role="alert" className="inline-error wf-error"><Icon name="alert" /><span>{error}</span></div>}

      {view && (
          <WorkflowRunsView
            key={root}
            visible={viewMode === 'runs'}
            root={root}
            view={view}
            onScheduleSaved={scheduleSaved}
            onRunUpdated={v => setView(current => current && {...current, recent: v.recent})}
            onError={setError}
            runs={runs}
            workflowNames={workflowNames}
            workflowRecords={workflowRecords}
            preferredWorkflowId={focusRequest?.workflowId || flow?.id}
            focusRequest={focusRequest}
            launchedRunId={launchedRunId}
            dirty={dirty}
            busy={busy}
            onRunJob={id => runNow(id)}
            onOpenNote={onOpenNote}
            onEditWorkflow={id => {
              if (!switchMode('canvas', {workflowId: id})) return
              setRightOpen(true); setPanel('inspect')
            }}
          />
        )}
      {!view ? !error && <p className="wf-empty">{tr('正在读取工作流…')}</p>
        : viewMode === 'yaml' ? <YamlEditor value={source} disabled={busy || !!confirm} onChange={next => { modified(); setSource(next) }} />
        : viewMode === 'runs' ? null : <div className="wf-workspace" data-left={leftOpen} data-right={rightOpen} data-ai={panel === 'ai'}
          style={rightWidth ? {'--wf-right': rightWidth + 'px'} as CSSProperties : undefined}
          inert={busy || !!confirm}>
          {leftOpen && <aside className="wf-library">
            <div className="wf-rail-section">
              <h3>
                <span>{tr('工作流')}<em>{draft.workflows.length}</em></span>
                <button className="icon-button" title={tr('新建工作流')} aria-label={tr('新建工作流')} onClick={create}><Icon name="plus" /></button>
              </h3>
              <div className="wf-list">
                {draft.workflows.map((r, i) => (
                  <div className="wf-list-item" key={r.id + ':' + i} data-active={index === i}>
                    <button aria-pressed={index === i} onClick={() => choose(i)}>
                      <i data-enabled={r.enabled !== false} />
                      <span>{r.name || r.id}</span>
                      {r.trigger.type === 'schedule' ? <Icon name="clock" /> : <small>{r.actions.length}</small>}
                    </button>
                    <button className="icon-button wf-list-copy" title={tr('复制工作流')} aria-label={tr('复制工作流')}
                      onClick={e => { e.stopPropagation(); duplicate(i) }}><Icon name="copy" /></button>
                  </div>
                ))}
              </div>
            </div>

            <div className="wf-rail-section">
              <h3><span>{tr('触发与条件')}</span></h3>
              <div className="wf-block-group">
                {setupBlocks.map(renderPaletteBlock)}
                <button className="wf-block" data-kind="trigger" disabled={!flow || flow.trigger.type === 'schedule'}
                  onClick={addScheduleTrigger}>
                  <span className="wf-node-badge"><Icon name="clock" /></span>
                  <span>{tr('定时触发')}</span>
                </button>
              </div>
            </div>

            <div className="wf-rail-section">
              <h3><span>{tr('执行动作')}</span></h3>
              <div className="wf-block-group">{actionBlocks.map(renderPaletteBlock)}</div>
            </div>
          </aside>}

          <main className="wf-main">
            {flow ? (
              <WorkflowCanvas key={canvasKey} flow={flow} change={change} selected={selected} select={select} add={add} plan={plan} warn={setError} />
            ) : (
              <div className="wf-empty">
                <div className="wf-empty-icon"><Icon name="workflow" /></div>
                <b>{tr('创建第一个工作流')}</b>
                <p>{tr('选择一个实体变化，连接要自动执行的动作。')}</p>
                <div className="wf-empty-actions">
                  <button className="primary-button" onClick={create}><Icon name="plus" />{tr('新建工作流')}</button>
                  <button className="plain-button wf-ai-btn" onClick={() => { setRightOpen(true); setPanel('ai') }}><Icon name="sparkles" />{tr('用 AI 对话生成')}</button>
                </div>
              </div>
            )}
            {latestRecord && latestOutcome && (
              <button type="button" className="wf-canvas-live" data-verdict={latestOutcome.verdict}
                onClick={() => switchMode('runs')}>
                <i className="wf-live-dot" data-status={latestOutcome.verdict} />
                <span className="wf-outcome-badge" data-verdict={latestOutcome.verdict}>{latestOutcome.badge}</span>
                <span className="wf-canvas-live-text">{latestOutcome.headline}</span>
                <span className="wf-canvas-live-cta">{tr('展开运行视图')} <Icon name="right" /></span>
              </button>
            )}
          </main>

          {rightOpen && <aside className="wf-details">
            <div className="wf-right-split" role="separator" aria-orientation="vertical" title={tr('拖动调整右侧宽度，双击恢复')}
              onPointerDown={beginSplitResize} onPointerMove={onSplitResize} onPointerUp={endSplitResize} onLostPointerCapture={endSplitResize}
              onDoubleClick={() => setRightWidth(undefined)} />
            <div className="wf-tabs wf-tabs-3" role="tablist" aria-label={tr('侧栏视图')}>
              <button role="tab" aria-selected={panel === 'inspect'} onClick={() => setPanel('inspect')}>
                {tr('配置')}
              </button>
              <button role="tab" aria-selected={panel === 'simulate'} disabled={!flow || !hasTrigger(flow)}
                onClick={() => { setPanel('simulate'); setSelected(null) }}>
                {tr('模拟')}
              </button>
              <button role="tab" className="wf-tab-ai" aria-selected={panel === 'ai'} onClick={() => setPanel('ai')}>
                <Icon name="sparkles" /><span>AI</span>
              </button>
            </div>
            <WorkflowAIChat active={panel === 'ai'} flow={flow} error={error} dirty={dirty} />
            <div className="wf-details-body" hidden={panel === 'ai'}>
              {!flow ? <section className="wf-inspector">
                <div className="wf-inspect-head">
                  <span className="wf-node-badge neutral"><Icon name="settings" /></span>
                  <div><h3>{tr('工作流设置')}</h3></div>
                </div>
                <p className="wf-hint">{tr('选择工作流或节点以查看设置。')}</p>
              </section>
                : panel === 'simulate' ? <Simulation flow={flow} plan={plan} busy={busy} dirty={dirty} run={simulate} runNow={() => void runNow()} reset={() => setPlan(null)} locate={locate} />
                : <WorkflowInspector flow={flow} change={change} selected={selected} remove={remove} duplicate={() => duplicate(index)} maxDepth={draft.max_depth ?? 5} setDepth={max_depth => edit({...draft, max_depth})} />}
            </div>
          </aside>}
        </div>}
    </div>
    {resizeEdges.map(edge => (
      <div key={edge} className={'wf-resize wf-resize-' + edge} aria-hidden="true"
        onPointerDown={e => beginWindowResize(e, edge)}
        onPointerMove={onWindowPointerMove}
        onPointerUp={endWindowPointer}
        onLostPointerCapture={endWindowPointer}>
        {edge === 'se' && <Icon name="resize" />}
      </div>
    ))}
  </div>
  {pendingRunJob?.root === root && (
    <WorkflowRunDialog
      job={pendingRunJob.job}
      busy={busy}
      onConfirm={skipNext => void executeRunNow(pendingRunJob.job.workflow_id, skipNext, pendingRunJob.root)}
      onClose={() => setPendingRunJob(null)}
    />
  )}
  </>
}

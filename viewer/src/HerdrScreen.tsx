import {useEffect, useRef, useState} from 'react'
import type {Terminal} from '@xterm/xterm'
import {agentApi, copyText, errorText, type HerdrTerminal} from './api'
import {Icon} from './Icon'
import {terminalScroll} from './terminalScroll'

function panelSize(t: Terminal, grid: HTMLElement, box: HTMLElement) {
  const cols = Math.floor(box.clientWidth * t.cols / grid.offsetWidth)
  const rows = Math.floor(box.clientHeight * t.rows / grid.offsetHeight)
  return {
    cols: Math.max(2, Math.min(1000, Number.isFinite(cols) ? cols : t.cols)),
    rows: Math.max(1, Math.min(1000, Number.isFinite(rows) ? rows : t.rows)),
  }
}

export function HerdrScreen({id, generation, live, save}: {
  id: string; generation: number; live?: HerdrTerminal; save: (text: string) => void
}) {
  const host = useRef<HTMLDivElement>(null), viewport = useRef<HTMLDivElement>(null)
  const view = useRef<ReturnType<typeof terminalScroll> | null>(null)
  const terminal = useRef<Terminal | null>(null)
  const [issue, setIssue] = useState(''), [retry, setRetry] = useState(0)
  const [selection, setSelection] = useState(''), [fit, setFit] = useState(false)
  const [size, setSize] = useState(''), [scale, setScale] = useState(1)
  const [following, setFollowing] = useState(true), [pending, setPending] = useState(false)
  const [control, setControl] = useState(false), [available, setAvailable] = useState(false)
  const fitWidth = useRef(false)

  useEffect(() => {
    fitWidth.current = fit && !control
    if (view.current) setScale(view.current.layout(fitWidth.current))
  }, [fit, control])

  // Polling may report the size we just sent. Never reopen an attach for it.
  useEffect(() => {
    const t = terminal.current, cols = live?.cols, rows = live?.rows
    if (!control && t && cols && rows && cols > 0 && rows > 0 && cols <= 1000 && rows <= 1000) {
      t.resize(cols, rows)
      setSize(cols + ' × ' + rows)
    }
  }, [control, live?.cols, live?.rows])

  useEffect(() => {
    const ctl = new AbortController(), {signal} = ctl
    const request = {card_id: id, generation, watch_id: crypto.getRandomValues(new Uint32Array(4)).join('-')}
    const grid = host.current!, box = viewport.current!
    setIssue(''); setSelection(''); setSize(''); setFollowing(true); setPending(false); setAvailable(false)
    box.scrollTo(0, 0)
    let observer: ResizeObserver | undefined, timer: number | undefined
    let t: Terminal | undefined, queue = Promise.resolve(), paused = false, unread = false
    const close = () => {
      if (signal.aborted) return
      ctl.abort()
      observer?.disconnect()
      clearTimeout(timer)
      void agentApi.watchHerdr({...request, action: 'close'}).catch(() => {})
    }
    const fail = (err: unknown) => {
      if (signal.aborted) return
      setIssue(errorText(err))
      if (t) t.options.disableStdin = true
      close()
    }
    // Serialize input and sizes independently of the outstanding screen read.
    function send(event: {action: 'input'; data: string} | {action: 'resize'; cols: number; rows: number}) {
      queue = queue.then(async () => {
        if (!signal.aborted) await agentApi.watchHerdr({...request, ...event}, signal)
      }).catch(fail)
    }
    function write(bytes: Uint8Array) {
      for (let i = 0; i < bytes.length; i += 16384) {
        send({action: 'input', data: btoa(String.fromCharCode(...bytes.subarray(i, i + 16384)))})
      }
    }
    const watch = async () => {
      const {Terminal} = await import('@xterm/xterm')
      if (signal.aborted) return
      const term = new Terminal({
        disableStdin: true, scrollback: 3000, scrollOnUserInput: false, cursorInactiveStyle: 'outline',
        fontSize: 13, lineHeight: 1.18, fontFamily: 'Menlo, Consolas, "Liberation Mono", monospace',
        theme: {background: '#141619', foreground: '#d6dbe3', cursor: '#cbd5e1', selectionBackground: '#37516a', green: '#81d69d', blue: '#7cb5ff'},
      })
      t = term
      for (const code of [8, 52]) term.parser.registerOscHandler(code, () => true)
      term.open(grid)
      const dimensions = control ? panelSize(term, grid, box) : {}
      let frame = await agentApi.watchHerdr({...request, action: 'open', control, ...dimensions}, signal)
      // Slow startup can yield empty responses before the initial size frame.
      while (!signal.aborted && !frame.ended && (!frame.cols || !frame.rows)) {
        frame = await agentApi.watchHerdr({...request, action: 'read'}, signal)
      }
      if (signal.aborted) return
      if (!frame.cols || !frame.rows) throw new Error('终端连接失败')
      term.resize(frame.cols, frame.rows)
      terminal.current = term
      setSize(frame.cols + ' × ' + frame.rows)
      setAvailable(!!frame.can_control)
      const scroll = view.current = terminalScroll(term, box, grid, control, (follow) => {
        paused = !follow
        setFollowing(follow)
        if (follow) { unread = false; setPending(false) }
      })
      term.onSelectionChange(() => {
        setSelection(term.getSelection())
        if (term.hasSelection()) scroll.follow(false)
      })
      if (control) {
        term.options.disableStdin = false
        term.onData((s) => write(new TextEncoder().encode(s)))
        term.onBinary((s) => write(Uint8Array.from(s, (c) => c.charCodeAt(0))))
        term.focus()
      }
      observer = new ResizeObserver(() => {
        setScale(scroll.layout(fitWidth.current))
        if (!control || !box.clientWidth || !box.clientHeight) return
        clearTimeout(timer)
        timer = window.setTimeout(() => {
          const {cols, rows} = panelSize(term, grid, box)
          if (cols === term.cols && rows === term.rows) return
          term.resize(cols, rows)
          setSize(cols + ' × ' + rows)
          send({action: 'resize', cols, rows})
        }, 90)
      })
      observer.observe(box); observer.observe(grid)
      setScale(scroll.layout(fitWidth.current))

      while (!signal.aborted) {
        frame = await agentApi.watchHerdr({...request, action: 'read'}, signal)
        if (signal.aborted) return
        if (frame.ended) throw new Error('终端已断开')
        if (!frame.data) continue
        const bytes = Uint8Array.from(atob(frame.data), (c) => c.charCodeAt(0))
        await new Promise<void>((resolve) => term.write(bytes, resolve))
        if (signal.aborted) return
        scroll.update()
        if (paused && !unread) { unread = true; setPending(true) }
      }
    }
    void watch().catch(fail)
    return () => {
      close()
      view.current?.dispose(); view.current = null
      t?.dispose(); terminal.current = null; grid.replaceChildren()
    }
  }, [id, generation, retry, control])

  return (
    <div className="herdr-screen" data-control={control}>
      <div className="herdr-viewport" ref={viewport} onKeyDown={(e) => { if (control) e.stopPropagation() }}>
        <div className="herdr-size"><div className="herdr-grid" ref={host} /></div>
      </div>
      <div className="herdr-info">
        {issue ? <><span role="alert" title={issue}>{issue}</span><button onClick={() => setRetry((n) => n + 1)}><Icon name="refresh" />重新连接</button></>
          : selection ? <><span>已选中 {selection.length} 字</span><button onClick={() => void copyText(selection)}><Icon name="copy" />复制</button><button onClick={() => save(selection)}>存为笔记</button></>
          : <>
            <span>{size ? (control ? '交互' : '只读') + ' · ' + size : '正在连接终端…'}</span>
            <button aria-pressed={following} data-pending={pending} title={following ? '暂停跟随，终端继续输出' : '回到最新输出并恢复跟随'}
              onClick={() => { view.current?.follow(!following); if (control) terminal.current?.focus() }}>
              {following ? '跟随输出' : '↓ 回到底部'}
            </button>
            {!control && <button aria-pressed={fit} onClick={() => setFit(!fit)}><Icon name="fit" />{fit ? Math.round(scale * 100) + '%' : '适宽'}</button>}
          </>}
        {(control || (available && !issue)) && <button className="herdr-control" aria-pressed={control}
          title={control ? '切换回只读，终端继续运行' : '按面板大小调整当前终端，直接发送键盘输入和粘贴内容'}
          onClick={() => setControl(!control)}><Icon name="terminal" />{control ? '退出接管' : '接管终端'}</button>}
      </div>
    </div>
  )
}

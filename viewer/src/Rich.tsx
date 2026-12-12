import {useEffect, useState} from 'react'
import {useDesk} from './desk'
import {errorText, readAsset} from './api'
import katex from 'katex'
import highlight from 'highlight.js/lib/common'
import DOMPurify from 'dompurify'

export function Formula({value, block}: {value: string; block: boolean}) {
  try {
    const html = katex.renderToString(value, {
      displayMode: block,
      throwOnError: true,
      trust: false,
      maxSize: 20,
      maxExpand: 500,
    })
    return <span className="formula" dangerouslySetInnerHTML={{__html: html}} />
  } catch {
    return <code title="公式解析失败">{value}</code>
  }
}

let diagramId = 0
const loadDiagrams = () =>
  import('mermaid').then(({default: mermaid}) => {
    mermaid.initialize({
      startOnLoad: false,
      securityLevel: 'strict',
      suppressErrorRendering: true,
      htmlLabels: false,
      flowchart: {htmlLabels: false},
    })
    return mermaid
  })
let renderer: ReturnType<typeof loadDiagrams> | undefined
function Diagram({code}: {code: string}) {
  const [image, setImage] = useState('')
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    let canceled = false
    setImage('')
    setFailed(false)
    const timer = setTimeout(async () => {
      try {
        const mermaid = await (renderer ??= loadDiagrams())
        if (canceled) return
        const {svg} = await mermaid.render('leafDiagram' + ++diagramId, code)
        const clean = DOMPurify.sanitize(svg, {
          USE_PROFILES: {svg: true, svgFilters: true},
          FORBID_TAGS: ['foreignObject', 'image', 'a', 'script'],
        })
        if (!canceled) setImage('data:image/svg+xml;charset=utf-8,' + encodeURIComponent(clean))
      } catch {
        if (!canceled) setFailed(true)
      }
    }, 300)
    return () => {
      canceled = true
      clearTimeout(timer)
    }
  }, [code])
  return image ? (
    <img className="diagram" src={image} alt="Mermaid 图表" />
  ) : (
    <pre>
      {failed ? '图表解析失败\n' : ''}
      {code}
    </pre>
  )
}

export function CodeBlock({language, code}: {language: string; code: string}) {
  const lang = language.split(/\s/)[0].toLowerCase()
  if (lang === 'mermaid') return <Diagram code={code} />
  if (!lang || !highlight.getLanguage(lang) || code.length > 150000)
    return (
      <pre>
        <code>{code}</code>
      </pre>
    )
  const html = highlight.highlight(code, {language: lang, ignoreIllegals: true}).value
  return (
    <pre>
      <code dangerouslySetInnerHTML={{__html: html}} />
    </pre>
  )
}

export const isMedia = (target: string) => /\.(png|jpe?g|webp|gif|pdf)([?#]|$)/i.test(target)
export function Asset({origin, target, wiki, label}: {origin: string; target: string; wiki: boolean; label: string}) {
  const {root, revision} = useDesk()
  const [src, setSrc] = useState('')
  const [error, setError] = useState('')
  useEffect(() => {
    const ctl = new AbortController()
    setError('')
    readAsset(root, origin, target, wiki, ctl.signal)
      .then((data) => {
        if (!ctl.signal.aborted) setSrc(data)
      })
      .catch((e) => {
        if (!ctl.signal.aborted) setError(errorText(e))
      })
    return () => ctl.abort()
  }, [root, origin, target, wiki, revision])
  if (error)
    return (
      <span className="unresolved-link" title={error}>
        {target}
      </span>
    )
  if (!src) return <span>{label || target}…</span>
  const page = target.match(/#page=(\d+)/)?.[1]
  if (src.startsWith('data:application/pdf;'))
    return (
      <object aria-label={target} className="pdf" type="application/pdf" data={src + (page ? '#page=' + page : '')}>
        {target}
      </object>
    )
  return <img loading="lazy" src={src} alt={label || target} width={/^\d+$/.test(label) ? Number(label) : undefined} />
}

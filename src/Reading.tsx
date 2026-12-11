import {useMemo} from 'react'
import type {ReactNode} from 'react'
import type {Document} from './api'
import {Lexer,type Token} from 'marked'

interface Props {doc:Document;open:(path:string)=>void}
export function Reading({doc,open}:Props){
  const body=useMemo(()=>{
    const front=doc.content.match(/^\uFEFF?---[ \t]*\r?\n([\s\S]*?)\r?\n(?:---|\.\.\.)[ \t]*(?:\r?\n|$)/)
    return {meta:front?.[1],tokens:new Lexer({gfm:true}).lex(front?doc.content.slice(front[0].length):doc.content)}
  },[doc.content])
  const byRaw=useMemo(()=>new Map((doc.links||[]).map(l=>[l.kind+'\0'+l.raw,l])),[doc.links])
  function link(target:string,body:ReactNode,key:number|string,kind:string){
    const ref=byRaw.get(kind+'\0'+target)
    if(ref?.target&&ref.status==='resolved')return <button className="reading-link" key={key} title={ref.target} onClick={()=>open(ref.target!)}>{body}</button>
    if(ref)return <span className="unresolved-link" key={key} title={ref.status==='ambiguous'?'同名笔记，链接目标不唯一':'当前索引未解析此链接'}>{body}</span>
    if(/^https?:\/\//i.test(target))return <a key={key} href={target} target="_blank" rel="noreferrer">{body}</a>
    return <span key={key}>{body}</span>
  }
  function text(value:string){
    return value.split(/(!?\[\[[^\]\n]+\]\])/g).map((part,i)=>{
      if(!(part.startsWith('[[')||part.startsWith('![['))||!part.endsWith(']]'))return part
      const embed=part.startsWith('!')
      const [target,alias]=part.slice(embed?3:2,-2).split('|')
      return link(target,alias||target,i,embed?'embed':'wikilink')
    })
  }
  function nodes(parts:Token[]|undefined): ReactNode {
    return parts?.map((t,i):ReactNode=>{
      switch(t.type){
        case 'space':return null
        case 'heading':{const Tag=(['h2','h2','h3','h4','h5','h6','h6'] as const)[t.depth as 1]||'h3';return <Tag key={i}>{nodes(t.tokens)}</Tag>}
        case 'paragraph':return <p key={i}>{nodes(t.tokens)}</p>
        case 'strong':return <strong key={i}>{nodes(t.tokens)}</strong>
        case 'em':return <em key={i}>{nodes(t.tokens)}</em>
        case 'del':return <del key={i}>{nodes(t.tokens)}</del>
        case 'blockquote':return <blockquote key={i}>{nodes(t.tokens)}</blockquote>
        case 'code':return <pre key={i}><code>{t.text}</code></pre>
        case 'codespan':return <code key={i}>{t.text}</code>
        case 'link':return link(t.href,nodes(t.tokens),i,'markdown')
        case 'image':return link(t.href,t.text||t.href,i,'image')
        case 'br':return <br key={i}/>
        case 'hr':return <hr key={i}/>
        case 'list':{const list=t.items.map((item:{tokens:Token[];task?:boolean;checked?:boolean},j:number)=><li key={j}>{item.task&&<input type="checkbox" checked={!!item.checked} readOnly disabled/>}{nodes(item.tokens)}</li>);return t.ordered?<ol key={i} start={Number(t.start)||1}>{list}</ol>:<ul key={i}>{list}</ul>}
        case 'table':return <div className="reading-table" key={i}><table><thead><tr>{t.header.map((c:{tokens:Token[]},j:number)=><th key={j}>{nodes(c.tokens)}</th>)}</tr></thead><tbody>{t.rows.map((row:{tokens:Token[]}[],j:number)=><tr key={j}>{row.map((c,k)=><td key={k}>{nodes(c.tokens)}</td>)}</tr>)}</tbody></table></div>
        case 'text':return <span key={i}>{t.tokens?nodes(t.tokens):text(t.text)}</span>
        case 'escape':case 'html':return <span key={i}>{t.text}</span>
        default:return <span key={i}>{t.raw}</span>
      }
    })
  }
  return <article className="reading">{body.meta&&<details className="frontmatter"><summary>笔记属性</summary><pre>{body.meta}</pre></details>}{nodes(body.tokens)}</article>
}

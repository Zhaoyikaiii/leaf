import {lex} from './markdown.ts'
import {tr} from './i18n.ts'

export type FollowUpPlan = {id: string; title: string}

// Accept alternatives in headings, list items, paragraphs and comparison tables.
// Ignore quoted examples, code, nested action lists and ordinary numbered steps.
export function followUpPlans(markdown: string): FollowUpPlan[] {
  const prefixed: FollowUpPlan[] = [], bare: FollowUpPlan[] = []
  const plain = (line: string) => line.trim().replace(/\*\*|__|`/g, '').replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
  function candidate(line: string, tableTitle?: string) {
    const clean = plain(line)
    const match = clean.match(/^(?:(方案|选项|Plan|Option)\s*)?([A-Z一二三四五六七八九1-9])(?:(?:\s*[：:、.．)）|—-]\s*|\s+)(.+))?$/i)
    if (!match || (!match[1] && !/^[A-Z]$/.test(match[2]))) return
    const id = match[2].toUpperCase()
    const title = match[3]?.trim() ?? plain(tableTitle ?? '')
    if (!title || title.length > 160 || /^[\/／]/.test(title)) return
    if (!match[1] && tableTitle === undefined && !/^[A-Z]\s*[：:、.．)）—-]/.test(clean)) return
    const group = match[1] ? prefixed : bare
    group.push({id, title})
  }
  for (const token of lex(markdown)) {
    if (token.type === 'heading') candidate(token.text)
    if (token.type === 'paragraph') for (const line of token.text.split('\n')) candidate(line)
    if (token.type === 'list') for (const item of token.items) candidate(item.text.split('\n')[0])
    if (token.type === 'table') for (const row of token.rows) {
      candidate(row[0]?.text ?? '', row[1]?.text)
    }
  }
  // An unrelated Q/A section must never redefine an explicitly labelled option.
  const plans = new Map<string, FollowUpPlan>()
  for (const plan of prefixed.length ? prefixed : bare) {
    if (plans.has(plan.id) && plans.get(plan.id)?.title !== plan.title) return []
    plans.set(plan.id, plan)
  }
  if (!prefixed.length && !'ABCDEFGH'.startsWith([...plans.keys()].join(''))) return []
  return plans.size >= 2 && plans.size <= 8 ? [...plans.values()] : []
}

export const planFormat = 'When presenting mutually exclusive alternatives, label each on a separate Markdown line as **方案 A：short title**, **方案 B：short title**, etc. In English use **Option A: short title**. List required confirmations separately. Do not invent alternatives.'

export function planRequest(plan: FollowUpPlan, details: string) {
  return [
    tr('请按上一轮的方案 {0}（{1}）执行。', plan.id, plan.title),
    tr('只执行该方案中已明确的内容。若仍有待确认事项、缺少参数或无法找到原方案，先向我确认，不要推测或执行变更。'),
    details.trim(),
  ].filter(Boolean).join('\n')
}

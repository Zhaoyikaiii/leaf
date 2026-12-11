import { execFile } from 'node:child_process'
import { promisify } from 'node:util'

const execute = promisify(execFile)

async function leaf(args, signal) {
  try {
    const { stdout } = await execute(process.platform === 'win32' ? 'leaf.exe' : 'leaf',
      ['--bound-vault', '--json', ...args],
      { encoding: 'utf8', windowsHide: true, maxBuffer: 64 * 1024 * 1024, signal })
    return JSON.parse(stdout)
  } catch (error) {
    if (error.code === 'ENOENT') throw new Error('Orca 找不到 Leaf CLI，请检查主机上的 Leaf 安装。')
    const message = error.stderr?.trim() || error.message
    if (/unknown (flag|command)/i.test(message)) throw new Error('请更新 Leaf CLI 至支持 task review 的版本。')
    if (message.includes('approval review changed')) throw new Error('审批单或复核材料已更新，请刷新并重新核对。')
    throw new Error(message)
  }
}

const ref = ({ id, path, title }) => ({ id, path, title })

function batch(items, requested, size) {
  const pages = Math.max(1, Math.ceil(items.length / size))
  const page = Math.min(pages - 1, Math.max(0, Number.isSafeInteger(requested) ? requested : 0))
  return { items: items.slice(page * size, (page + 1) * size), page, pages, total: items.length }
}

// Keep each native Markdown control and worker reply below Orca's size limits.
// Page by Unicode code point so even an unbroken line remains fully readable.
function markdown(body, requested) {
  const { items, page, pages } = batch(Array.from(body), requested, 6000)
  return { text: items.join(''), page, pages }
}

function viewOf(queue, input) {
  const pending = batch(queue.pending, input.pendingPage, 32)
  const ready = batch(queue.ready, input.readyPage, 12)
  const doc = queue.review
  if (!doc) return { pending, ready, review: null }
  const evidence = batch(doc.evidence, input.evidencePage, 32)
  const selected = evidence.items.find(note => note.path === input.evidence) || evidence.items[0]
  return { pending, ready, review: {
    ...ref(doc), task: doc.task, decision: doc.decision, revision: doc.revision,
    body: markdown(doc.body, input.bodyPage),
    evidence: { ...evidence, items: evidence.items.map(ref) },
    record: selected ? { ...ref(selected), producer: selected.producer || '', result: selected.result || '',
      summary: selected.summary, body: markdown(selected.body, input.recordPage) } : null
  } }
}

export default function activate(orca) {
  orca.panels.handle('approval.view', async (input = {}, { signal }) => {
    const args = ['task', 'review']
    if (input.approval) args.push('--', input.approval)
    return viewOf(await leaf(args, signal), input)
  })
  orca.panels.handle('approval.accept', async ({ approval, revision }) => {
    if (typeof approval !== 'string' || !approval || !/^[a-f0-9]{64}$/.test(revision)) {
      throw new Error('请重新打开要通过的审批单。')
    }
    // Once submitted, let Leaf finish the locked write even if the panel closes.
    await leaf(['task', 'approve', '--decision', 'approved', '--review-revision', revision, '--', approval])
    return { saved: true }
  })
}

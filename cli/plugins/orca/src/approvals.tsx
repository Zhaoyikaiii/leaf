import {
  atom, Badge, Button, Callout, Collapsible, Heading, IconButton, Input, List, ListItem, Markdown,
  plugin, read, Row, Select, Separator, set, Spinner, Stack, Text
} from 'orca'
import type { Group, Pages, Review, View, ViewRequest } from './protocol'

const view = atom<View | null>(null)
const busy = atom(false)
const error = atom('')
const notice = atom('')
const finding = atom(false)
const identifier = atom('')
let selection: ViewRequest = {}
const timeout = { timeoutMs: 120000 }

function message(e: unknown) {
  return e instanceof Error ? e.message : String(e)
}

async function load(next: ViewRequest) {
  set(busy, true)
  set(error, '')
  try {
    const result = await plugin.request('approval.view', next, timeout)
    selection = { ...next, approval: result.review?.path }
    set(view, result)
  } catch (e) {
    set(error, message(e))
  } finally {
    set(busy, false)
  }
}

function browse(next: ViewRequest) {
  if (read(busy)) return
  set(notice, '')
  return load(next)
}

async function openIdentifier() {
  const id = read(identifier).trim()
  if (!id || read(busy)) return
  await browse({ approval: id })
  if (!read(error)) set(finding, false)
}

async function approve() {
  const doc = read(view)?.review
  if (read(busy) || read(error) || doc?.decision !== 'pending') return
  set(busy, true)
  set(notice, '')
  try {
    await plugin.request('approval.accept', { approval: doc.path, revision: doc.revision }, timeout)
    set(notice, doc.id + ' 已通过')
  } catch (e) {
    set(error, message(e))
    set(busy, false)
    return
  }
  // The write and the read have distinct outcomes. A refresh error leaves
  // the saved decision visible and never automatically sends it a second time.
  await load({ ...selection, readyPage: 0 })
}

export function setup() {
  void load({})
}

function Pager({ group, change }: { group: Pages; change: (page: number) => void }) {
  if (group.pages <= 1) return null
  return <Row gap="sm">
    <Button size="sm" variant="ghost" disabled={read(busy) || group.page === 0}
      onPress={() => change(group.page - 1)}>上一页</Button>
    <Text muted size="xs">{group.page + 1} / {group.pages}</Text>
    <Button size="sm" variant="ghost" disabled={read(busy) || group.page + 1 >= group.pages}
      onPress={() => change(group.page + 1)}>下一页</Button>
  </Row>
}

function ReadyTasks({ group }: { group: Group }) {
  return <Stack gap="xs">
    <Heading level={2}>可开始任务</Heading>
    {group.total ? <List label="可开始任务">{group.items.map(item =>
      <ListItem key={item.path} title={item.id} description={item.title} />
    )}</List> : <Text muted>当前没有可开始的任务。</Text>}
    <Pager group={group} change={page => browse({ ...selection, readyPage: page })} />
  </Stack>
}

function Evidence({ doc }: { doc: Review }) {
  const record = doc.record
  if (!record) return <Text muted>尚无关联证据。</Text>
  const group = doc.evidence
  return <Stack gap="xs">
    <Heading level={2}>复核结论</Heading>
    {group.total > 1 ? <Select label="复核证据" labelHidden value={record.path} disabled={read(busy)}
      options={group.items.map(item => ({ value: item.path, label: item.title }))}
      onChange={path => browse({ ...selection, evidence: path, recordPage: 0 })} />
      : <Text weight="semibold">{record.title}</Text>}
    <Pager group={group} change={page => browse({ ...selection, evidencePage: page, evidence: undefined, recordPage: 0 })} />
    <Row gap="sm" wrap>
      {record.producer ? <Text weight="semibold">{record.producer}</Text> : null}
      {record.result === 'passed' ? <Badge tone="success">复核通过</Badge> :
        record.result ? <Text muted size="xs">{record.result}</Text> : null}
    </Row>
    {record.summary ? <Text>{record.summary}</Text> : null}
    <Collapsible key={record.path} title="复核全文" description={record.id}>
      <Markdown content={record.body.text} />
      <Pager group={record.body} change={page => browse({ ...selection, recordPage: page })} />
    </Collapsible>
  </Stack>
}

export default function Approvals() {
  const data = read(view)
  const doc = data?.review
  const waiting = read(busy)
  const failure = read(error)
  const saved = read(notice)
  const approved = doc?.decision === 'approved' || Boolean(saved)
  return <Stack gap="md">
    <Row justify="between">
      <Heading>{doc?.id || '待审批'}</Heading>
      <Row gap="xs">
        <IconButton icon="search" label="按编号打开审批单" disabled={waiting} onPress={() => set(finding, !read(finding))} />
        <IconButton icon="refresh" label="刷新审批和任务" disabled={waiting} onPress={() => browse(selection)} />
      </Row>
    </Row>
    {read(finding) ? <Row gap="xs">
      <Input label="审批单 ID" labelHidden placeholder="审批单 ID" value={read(identifier)}
        onChange={value => set(identifier, value)} onSubmit={openIdentifier} />
      <Button variant="outline" disabled={waiting || !read(identifier).trim()} onPress={openIdentifier}>打开</Button>
    </Row> : null}
    {failure ? <Callout tone="danger" title="审批面板遇到问题"><Text>{failure}</Text>
      <Button variant="ghost" disabled={waiting} onPress={() => browse({})}>返回待审批列表</Button>
    </Callout> : null}
    {waiting ? <Spinner label="正在读取或保存审批" /> : null}
    {saved ? <Callout tone="success" title={saved} /> : null}
    {data && approved ? <ReadyTasks group={data.ready} /> : null}
    {data && (data.pending.total > 1 || (doc?.decision !== 'pending' && data.pending.total > 0)) ?
      <Stack gap="xs">
        <Select label="待审批单" value={data.pending.items.some(item => item.path === doc?.path) ? doc!.path : ''}
          placeholder="选择审批单" disabled={waiting}
          options={data.pending.items.map(item => ({ value: item.path, label: item.id + ' · ' + item.title }))}
          onChange={path => browse({ approval: path, pendingPage: data.pending.page })} />
        <Pager group={data.pending} change={page => browse({ ...selection, pendingPage: page })} />
      </Stack> : null}
    {doc ? <Stack gap="sm">
      <Row gap="sm" wrap>
        <Text weight="semibold">{doc.task.id}</Text>
        <Badge tone={approved ? 'success' : 'neutral'}>{approved ? '已通过' : doc.decision === 'pending' ? '待审批' : '需修改'}</Badge>
      </Row>
      <Text>{doc.task.title}</Text>
      <Collapsible key={doc.path} title="审批单正文" description={doc.title}>
        <Markdown content={doc.body.text} />
        <Pager group={doc.body} change={page => browse({ ...selection, bodyPage: page })} />
      </Collapsible>
      <Separator />
      <Evidence doc={doc} />
      {doc.decision === 'pending' && !approved ?
        <Button icon="check" variant="solid" disabled={waiting || Boolean(failure)} onPress={approve}>通过</Button> : null}
    </Stack> : data ? <Text muted>没有待审批的审批单。</Text> : null}
    {data && !approved ? <Stack gap="sm"><Separator /><ReadyTasks group={data.ready} /></Stack> : null}
  </Stack>
}

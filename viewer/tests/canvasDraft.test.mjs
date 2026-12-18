import test from 'node:test'
import assert from 'node:assert/strict'
import {canvasDrafts} from '../src/canvasDraft.ts'

const key = 'wuwei.draft.v1.' + JSON.stringify(['vault', 'A.md'])
const disk = {path: 'A.md', content: '# A', content_hash: 'a'}
const conflict = {path: disk.path, content_hash: 'b', current_content: '# Disk', difference: {start_line: 1}}

function fixture(t, overrides = {}) {
  const cache = new Map()
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (k) => cache.get(k),
      setItem: (k, v) => cache.set(k, v),
      removeItem: (k) => cache.delete(k),
    },
  })
  const calls = []
  const services = {
    read: async () => disk,
    write: async (path, content, hash) => {
      calls.push({path, content, hash})
      return {content_hash: 'saved'}
    },
    lint: async () => [],
    delay: () => 1000,
    report: () => {},
    refresh: () => {},
    ...overrides,
  }
  const drafts = canvasDrafts('vault', services)
  const session = drafts.get(disk.path)
  const stop = session.subscribe(() => {})
  t.after(() => {
    stop()
    delete globalThis.localStorage
  })
  return {session, drafts, calls, stop, cache, services}
}

test('two cards share one queue, including edits while a save is in flight', async (t) => {
  const gate = Promise.withResolvers()
  const {session, drafts, calls, services, cache} = fixture(t)
  const write = services.write
  services.write = async (...args) => {
    await gate.promise
    return write(...args)
  }
  await session.load(1)
  const other = drafts.get(disk.path)
  assert.equal(other, session)
  session.replace('first')
  const first = session.save()
  other.replace('second')
  assert.equal(drafts.unsaved(), disk.path)
  assert.equal(session.snapshot().busy, true)
  gate.resolve()
  await first
  assert.equal(session.snapshot().doc.content, 'second')
  assert.deepEqual(JSON.parse(cache.get(key)), {content: 'second', hash: 'saved'})
  await other.save()
  assert.deepEqual(
    calls.map((c) => [c.content, c.hash]),
    [
      ['first', 'a'],
      ['second', 'saved'],
    ]
  )
  assert.equal(drafts.unsaved(), undefined)
  assert.equal(cache.size, 0)
})

test('autosave debounces through closing the last card and releases the clean session', async (t) => {
  const {session, stop, drafts, calls} = fixture(t, {delay: () => 10})
  await session.load(1)
  session.replace('one')
  session.replace('two')
  stop()
  assert.equal(drafts.get(disk.path), session)
  await new Promise((resolve) => setTimeout(resolve, 45))
  assert.deepEqual(calls, [{path: 'A.md', content: 'two', hash: 'a'}])
  assert.notEqual(drafts.get(disk.path), session)
})

test('recovery never auto-overwrites a changed file, even after another reload', async (t) => {
  const {session, cache, calls} = fixture(t)
  cache.set(key, JSON.stringify({hash: 'older', content: 'draft'}))
  await session.load(1)
  session.replace('accidental input')
  assert.equal(session.snapshot().doc.content, disk.content)
  session.recover(true)
  assert.equal(session.snapshot().doc.content, 'draft')
  assert.equal(session.snapshot().conflict.content_hash, 'a')
  await session.save()
  assert.equal(calls.length, 0)
  assert.notEqual(JSON.parse(cache.get(key)).hash, disk.content_hash)
  session.discard()
  assert.equal(session.snapshot().doc.content, disk.content)
  assert.equal(cache.size, 0)
})

test('overwrite uses the displayed disk hash, a second race returns a new conflict', async (t) => {
  const {session, cache, calls, services} = fixture(t)
  services.write = async (_path, _text, hash) => {
    calls.push(hash)
    return {conflict: hash === 'a' ? conflict : {...conflict, current_content: 'latest', content_hash: 'c'}}
  }
  await session.load(1)
  session.replace('mine')
  await session.save()
  await session.save()
  await session.save('overwrite')
  assert.deepEqual(calls, ['a', 'b'])
  assert.equal(session.snapshot().doc.content, 'mine')
  assert.equal(JSON.parse(cache.get(key)).content, 'mine')
  session.discard()
  assert.equal(session.snapshot().doc.content, 'latest')
  assert.equal(session.snapshot().doc.content_hash, 'c')
  assert.equal(cache.size, 0)
})

test('stale index reads cannot undo a completed save and external updates preserve local edits', async (t) => {
  const {session, services} = fixture(t)
  await session.load(1)
  const gate = Promise.withResolvers()
  services.read = () => gate.promise
  const stale = session.load(2)
  session.replace('new')
  await session.save()
  gate.resolve(disk)
  await stale
  assert.equal(session.snapshot().doc.content, 'new')
  session.replace('pending')
  services.read = async () => ({...disk, content: 'external', content_hash: 'x'})
  await session.load(3)
  assert.equal(session.snapshot().doc.content, 'pending')
  assert.equal(session.snapshot().conflict.current_content, 'external')
  session.discard()
})

test('failed writes can be corrected or saved as a copy without losing subsequent edits', async (t) => {
  const {session, services, cache} = fixture(t, {
    write: async () => {
      throw Error('strict lint')
    },
  })
  await session.load()
  session.replace('invalid')
  await session.save()
  assert.equal(session.snapshot().error, 'strict lint')
  services.copy = async () => {
    session.replace('later')
    return 'copy.md'
  }
  await session.save('copy')
  assert.equal(JSON.parse(cache.get(key)).content, 'later')
  session.discard()
})

test('link targets can be unopened, unloaded, dirty or in conflict', async (t) => {
  const {drafts, session, calls} = fixture(t)
  assert.equal(await drafts.sourceHash('Other.md'), disk.content_hash)
  assert.equal(await drafts.sourceHash('A.md'), disk.content_hash)
  await session.load(1)
  session.replace('changed')
  assert.equal(await drafts.sourceHash('A.md'), 'saved')
  assert.equal(calls.length, 1)
  const second = fixture(t, {write: async () => ({conflict})})
  await second.session.load(1)
  second.session.replace('new')
  await assert.rejects(second.drafts.sourceHash('A.md'), /冲突/)
})

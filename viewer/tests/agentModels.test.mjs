import test from 'node:test'
import assert from 'node:assert/strict'
import {chooseModel, defaultHerdrAgent, herdrAgents, herdrAgentId, modelKey, selectedModel, validModelId} from '../src/agentModels.ts'

test('custom model IDs reject flags, whitespace and shell characters without changing the selection', () => {
  const key = modelKey('custom', 'herdr:codex')
  const selected = () => selectedModel('custom', 'herdr:codex')
  for (const id of ['0', 'team/model_1.2:tag@A+B-1', 'x'.repeat(128)]) {
    assert.equal(validModelId(id), true)
    chooseModel(key, id)
    assert.equal(selected(), id)
  }
  for (const id of ['--help', '-x', '.x', ' ', ' gpt', 'gpt ', 'a b', 'a\tb', 'a\n', 'a&b', 'a|b', 'a%b', 'a"b', 'x'.repeat(129)]) {
    assert.equal(validModelId(id), false)
    chooseModel(key, id)
    assert.equal(selected(), 'x'.repeat(128))
  }
  assert.equal(validModelId(''), true)
  chooseModel(key, '')
  assert.equal(selected(), '')
})

test('invalid model IDs already in storage are ignored', () => {
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  try {
    Object.defineProperty(globalThis, 'localStorage', {configurable: true, value: {getItem: () => '--flag'}})
    assert.equal(selectedModel('old vault', 'herdr:agy'), '')
  } finally {
    if (original) Object.defineProperty(globalThis, 'localStorage', original)
    else delete globalThis.localStorage
  }
})

test('models are scoped by vault and Herdr agent and never applied to shell sessions', () => {
  const key = modelKey('vault A', 'herdr:codex')
  chooseModel(key, 'pro')
  chooseModel(modelKey('vault A', 'herdr:agy'), 'quick')
  assert.equal(selectedModel('vault A', 'herdr:codex'), 'pro')
  assert.equal(selectedModel('vault A', 'herdr:agy'), 'quick')
  assert.equal(selectedModel('vault B', 'herdr:codex'), '')
  assert.equal(selectedModel('vault A', 'codex'), '')
  assert.equal(selectedModel('vault A', 'herdr:shell'), '')
  chooseModel(key, '')
  assert.equal(selectedModel('vault A', 'herdr:codex'), '')
})

test('only installed Herdr agents can handle AI requests or resume legacy traces', () => {
  const list = ['herdr:shell', 'herdr:terminal', 'herdr:codex', 'herdr:agy', 'herdr:gemini', 'gemini'].map(id =>
    ({id, runtime: id.includes(':') ? 'herdr' : 'acp', available: id !== 'herdr:gemini'}))
  assert.deepEqual(herdrAgents(list).map(p => p.id), ['herdr:codex', 'herdr:agy'])
  assert.equal(defaultHerdrAgent(list, 'gemini'), 'herdr:agy')
  assert.equal(herdrAgentId(list, 'codex'), 'herdr:codex')
  assert.equal(herdrAgentId(list, 'herdr:claude'), '')
  assert.equal(defaultHerdrAgent(list.slice(0, 2)), '')
})

test('model storage failure is reported while the session keeps the choice', () => {
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const key = modelKey('temporary', 'herdr:codex')
  try {
    Object.defineProperty(globalThis, 'localStorage', {configurable: true, value: {
      setItem() { throw Error('quota') },
      removeItem() { throw Error('quota') },
    }})
    assert.equal(chooseModel(key, 'test-model'), false)
    assert.equal(selectedModel('temporary', 'herdr:codex'), 'test-model')
    assert.equal(chooseModel(key, ''), false)
    assert.equal(selectedModel('temporary', 'herdr:codex'), '')
  } finally {
    if (original) Object.defineProperty(globalThis, 'localStorage', original)
    else delete globalThis.localStorage
  }
})

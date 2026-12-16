import assert from 'node:assert/strict'
import {existsSync, readFileSync} from 'node:fs'
import {registerHooks} from 'node:module'
import test from 'node:test'
import {Children, createElement, isValidElement} from 'react'
import {renderToStaticMarkup} from 'react-dom/server'
import ts from 'typescript'
import {tr} from '../src/i18n.ts'
import {createWorkflowGuard} from '../src/workflowGuard.ts'
import {placeBlock, toFlow} from '../src/workflows.ts'

// Load the viewer's TSX and extensionless imports in-process, without a build or a browser.
const src = new URL('../src/', import.meta.url).href
const hooks = registerHooks({
  resolve(name, context, next) {
    if (context.parentURL?.startsWith(src) && name.startsWith('./') && !/\.tsx?$/.test(name)) {
      name += existsSync(new URL(name + '.ts', context.parentURL)) ? '.ts' : '.tsx'
    }
    return next(name, context)
  },
  load(url, context, next) {
    if (!url.startsWith(src) || !url.endsWith('.tsx')) return next(url, context)
    const {outputText} = ts.transpileModule(readFileSync(new URL(url), 'utf8'), {
      fileName: url, compilerOptions: {target: ts.ScriptTarget.ESNext, module: ts.ModuleKind.ESNext, jsx: ts.JsxEmit.ReactJSX},
    })
    return {format:'module', source:outputText, shortCircuit:true}
  },
})
const {Desk} = await import('../src/desk.ts')
const {WorkflowInspector} = await import('../src/WorkflowInspector.tsx')
const {WorkflowCanvas} = await import('../src/WorkflowCanvas.tsx')
hooks.deregister()

function findElement(tree, match) {
  if (!isValidElement(tree)) return
  if (match(tree.props)) return tree
  for (const child of Children.toArray(tree.props.children)) {
    const found = findElement(child, match)
    if (found) return found
  }
}

function selectTrigger(flow, mode, selected = null) {
  let result, selector
  function Inspect() {
    const tree = WorkflowInspector({flow, selected, change: next => { result = next }, maxDepth: 4})
    selector = findElement(tree, props => props.label === (selected ? tr('触发时机') : tr('触发方式')))
    return tree
  }
  renderToStaticMarkup(createElement(Desk, {value:{schema:{}, nodes:[]}}, createElement(Inspect)))
  selector.props.set(mode)
  return result
}

const renderCanvas = flow => renderToStaticMarkup(createElement(WorkflowCanvas, {flow, selected:null, plan:null}))

for (const mode of ['schedule', 'event']) {
  test(`the inspector places the ${mode} trigger on a blank workflow and the canvas renders it`, () => {
    const blank = toFlow({id:'blank', trigger:{entity:''}, actions:[]})
    const next = selectTrigger(blank, mode)
    assert.equal(blank.ui.positions.trigger, undefined)
    assert.equal(next.trigger.type, mode === 'schedule' ? 'schedule' : 'transition')
    assert.deepEqual(next.ui.positions.trigger, placeBlock(blank, 'trigger').trigger)
    assert.match(renderCanvas(next), /data-kind="trigger"/)

    next.ui.positions.trigger = {x:220, y:160}
    const switched = selectTrigger(next, mode === 'schedule' ? 'created' : 'schedule', 'trigger')
    assert.deepEqual(switched.ui.positions.trigger, {x:220, y:160})
  })
}

test('the canvas supplies missing node and wire coordinates without editing the draft', () => {
  const flow = toFlow({id:'incomplete', trigger:{entity:'note'}, actions:[{type:'agent_prompt', id:'ask', prompt:'hello'}]})
  flow.ui.positions = {}
  const html = renderCanvas(flow)
  assert.match(html, /data-kind="trigger"/)
  assert.match(html, /data-kind="agent_prompt"/)
  assert.match(html, /class="wf-wire-path"/)
  assert.doesNotMatch(html, /NaN|undefinedpx/)
  assert.deepEqual(flow.ui.positions, {})
})

test('a dirty designer guards parent close, vault switches and tab unload until confirmed or clean', t => {
  const host = new EventTarget()
  let confirmed = false
  host.confirm = t.mock.fn(() => confirmed)
  const guard = createWorkflowGuard(host)
  function canUnload() {
    const event = new Event('beforeunload', {cancelable:true})
    Object.defineProperty(event, 'returnValue', {writable:true})
    return host.dispatchEvent(event)
  }
  assert.equal(guard.canDiscard(), true)
  assert.equal(canUnload(), true)
  assert.equal(host.confirm.mock.callCount(), 0)

  guard.onDirtyChange(true)
  assert.equal(guard.canDiscard(), false)
  assert.equal(host.confirm.mock.calls[0].arguments[0], tr('放弃未保存的工作流更改？'))
  assert.equal(guard.allowRootChange('other'), false)
  assert.equal(guard.allowRootChange('other'), false)
  assert.equal(host.confirm.mock.callCount(), 2, 'a declined external switch should not prompt on every poll')
  assert.equal(canUnload(), false)

  confirmed = true
  assert.equal(guard.canDiscard(), true)
  assert.equal(guard.allowRootChange('other', guard.revision), true)
  assert.equal(host.confirm.mock.callCount(), 3, 'the confirmed picker needs no second prompt')
  assert.equal(canUnload(), false, 'a cancelled picker leaves the draft dirty')
  guard.onDirtyChange(false)
  confirmed = false
  assert.equal(guard.canDiscard(), true)
  assert.equal(guard.allowRootChange('other'), true)
  assert.equal(canUnload(), true)
  assert.equal(host.confirm.mock.callCount(), 3)
})

test('a vault picker cannot discard a newer edit using an earlier confirmation', () => {
  const host = new EventTarget()
  host.confirm = () => true
  const guard = createWorkflowGuard(host)
  guard.onDirtyChange(true)
  assert.equal(guard.canDiscard(), true)
  const approved = guard.revision
  guard.onDirtyChange(true)
  host.confirm = () => false
  assert.equal(guard.allowRootChange('other', approved), false)
})

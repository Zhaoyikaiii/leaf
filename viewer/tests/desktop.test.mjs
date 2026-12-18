import assert from 'node:assert/strict'
import test from 'node:test'
import {initDesktopRuntime} from '../src/desktop.ts'

test('desktop material respects native accessibility changes and web needs no bridge', t => {
  const root = {dataset: {}, toggleAttribute(name, value) { this[name] = value }}
  assert.equal(initDesktopRuntime(root), undefined)
  assert.equal(root.dataset.platform, 'web')

  t.after(() => { delete globalThis.mygo })
  for (const platform of ['darwin', 'win32']) {
    let update
    globalThis.mygo = {
      platform, preferences: {reduceTransparency: true, highContrast: false},
      on(name, listener) {
        assert.equal(name, 'mygo:preferences')
        update = listener
        return () => { update = undefined }
      },
    }
    const dispose = initDesktopRuntime(root)
    assert.equal(root.dataset.platform, platform)
    assert.equal(root['data-opaque'], true)
    // 任一辅助功能开启时，侧栏都应保持不透明。
    for (const [reduceTransparency, highContrast, opaque] of [
      [false, false, false], [false, true, true], [true, true, true], [true, false, true],
    ]) {
      update({reduceTransparency, highContrast})
      assert.equal(root['data-opaque'], opaque)
    }
    dispose()
    assert.equal(update, undefined)
  }
})

test('sidebar toggles independently of the restored color settings', async t => {
  globalThis.matchMedia = () => ({matches: true})
  globalThis.document = {documentElement: {dataset: {theme: 'dark', palette: 'nord'}}}
  t.after(() => { delete globalThis.matchMedia; delete globalThis.document })
  const {useView} = await import('../src/store.ts')
  const {toggleSidebar, setSidebar, setPalette, setTheme} = useView.getState()
  const state = () => {
    const {theme, palette, sidebar} = useView.getState()
    return [theme, palette, sidebar]
  }
  assert.deepEqual(state(), ['dark', 'nord', 'views'])
  toggleSidebar('views')
  assert.deepEqual(state(), ['dark', 'nord', null])
  setPalette('silver35')
  setTheme('system')
  assert.deepEqual(state(), ['system', 'silver35', null])
  setSidebar('terminal')
  assert.deepEqual(state(), ['system', 'silver35', 'terminal'])
})

test('views, workflows, terminal and settings share one sidebar width and close on repeat', async t => {
  const screen = {matches: false}
  globalThis.matchMedia = () => screen
  globalThis.document = {documentElement: {dataset: {}}}
  t.after(() => { delete globalThis.matchMedia; delete globalThis.document })
  const {useView} = await import('../src/store.ts?docked')
  const {setSidebarWidth, toggleSidebar, closeDrawer} = useView.getState()
  const mode = () => useView.getState().sidebar
  assert.equal(mode(), null)
  toggleSidebar('workflows')
  assert.equal(mode(), 'workflows')
  closeDrawer()
  assert.equal(mode(), null)
  screen.matches = true
  setSidebarWidth(440)
  for (const tab of ['workflows', 'terminal', 'settings', 'workflows', 'views']) {
    toggleSidebar(tab)
    closeDrawer()
    assert.equal(mode(), tab)
    assert.equal(useView.getState().sidebarWidth, 440)
  }
  toggleSidebar('views')
  assert.equal(mode(), null)
  setSidebarWidth()
  assert.equal(useView.getState().sidebarWidth, undefined)
})

test('canvas preferences restore independently and still work without storage', async t => {
  const storage = new Map([['leaf.canvas.grid', 'false']])
  globalThis.matchMedia = () => ({matches: false})
  globalThis.document = {documentElement: {dataset: {}}}
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const local = {
    getItem: key => storage.get(key),
    setItem: (key, value) => storage.set(key, value),
  }
  Object.defineProperty(globalThis, 'localStorage', {value: local, configurable: true})
  t.after(() => {
    delete globalThis.matchMedia
    delete globalThis.document
    if (original) Object.defineProperty(globalThis, 'localStorage', original)
    else delete globalThis.localStorage
  })
  const {useView} = await import('../src/store.ts?canvas')
  const options = () => {
    const {graph, labels, grid, minimap} = useView.getState()
    return [graph, labels, grid, minimap]
  }
  assert.deepEqual(options(), [true, true, false, true])
  useView.getState().setCanvasOption('graph', false)
  assert.equal(storage.get('leaf.canvas.graph'), 'false')
  useView.getState().setCanvasOption('labels', false)
  assert.equal(storage.get('leaf.canvas.labels'), 'false')
  local.setItem = () => { throw new Error('storage disabled') }
  useView.getState().setCanvasOption('grid', true)
  assert.deepEqual(options(), [false, false, true, true])
})

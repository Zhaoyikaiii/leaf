import assert from 'node:assert/strict'
import test from 'node:test'
import {build} from 'esbuild'
import {initDesktopRuntime} from '../src/desktop.ts'
import {isTileShortcut, shortcutKeys} from '../src/shortcuts.ts'

test('walk and group shortcuts follow the desktop runtime or web platform', () => {
  // 原生窗口以运行时平台为准，网页版才根据浏览器识别 Apple 键盘。
  const cases = [
    ['darwin', 'Linux x86_64', '⌘', '⌥'],
    ['win32', 'MacIntel', 'Ctrl ', 'Alt+'],
    ['linux', 'Linux x86_64', 'Ctrl ', 'Alt+'],
    ['web', 'MacIntel', '⌘', '⌥'],
    ['web', 'iPad', '⌘', '⌥'],
    ['web', 'Win32', 'Ctrl ', 'Alt+'],
    ['web', 'Linux x86_64', 'Ctrl ', 'Alt+'],
  ]
  for (const [platform, browser, command, alt] of cases) {
    const keys = shortcutKeys(platform, browser)
    assert.equal(keys.mac, platform === 'darwin')
    assert.deepEqual([keys.command, keys.alt, keys.tile, keys.back, keys.forward],
      [command, alt, alt + 'T', alt + '←', alt + '→'], platform + ' / ' + browser)
  }
})

test('tiling needs exactly Option or Alt with physical T and at least one visible note', () => {
  const base = {code: 'KeyT', key: 't', altKey: true}
  const cases = [
    // macOS 的 Option 改变输入字符，实体键仍是 KeyT。
    ['macOS Option+T', {key: '†'}, 2, true],
    ['Windows and Linux Alt+T', {}, 3, true],
    ['different physical key', {code: 'KeyY'}, 2, false],
    // 普通输入、浏览器新标签页和其他组合键都不能触发平铺。
    ['typing t', {altKey: false}, 2, false],
    ['Ctrl+T', {altKey: false, ctrlKey: true}, 2, false],
    ['Command+T', {altKey: false, metaKey: true}, 2, false],
    ['Ctrl+Alt+T', {ctrlKey: true}, 2, false],
    ['Command+Option+T', {metaKey: true}, 2, false],
    ['Shift+Alt+T', {shiftKey: true}, 2, false],
    // 与工具栏按钮的显示条件一致：即使其他卡片已收起到 Dock，留下的单张可见笔记也能平铺。
    ['one visible note', {}, 1, true],
    ['empty canvas', {}, 0, false],
  ]
  for (const [name, event, count, expected] of cases) {
    assert.equal(isTileShortcut({...base, ...event}, count), expected, name)
  }
})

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

async function vaultRenderer(desktop) {
  const {outputFiles} = await build({
    stdin: {
      contents: `
        import {renderToStaticMarkup} from 'react-dom/server.edge'
        import {QueryClient, QueryClientProvider} from '@tanstack/react-query'
        import {Desk} from '../src/desk'
        import {setLanguage} from '../src/i18n'
        import {SettingsPanel, VaultControls} from '../src/WorkspaceDialogs'
        export function render(locale, recent, tab = 'vault', workbench = false) {
          setLanguage(locale)
          if (recent) return renderToStaticMarkup(<VaultControls recent={recent} root={recent[0] || ''} busy={false} />)
          return renderToStaticMarkup(<QueryClientProvider client={new QueryClient()}>
            <Desk value={{root: '/notes'}}>
              <SettingsPanel tab={tab} workbench={workbench} agents={{}} groups={[]} vault={{recent: []}} />
            </Desk>
          </QueryClientProvider>)
        }
      `,
      resolveDir: import.meta.dirname, loader: 'tsx',
    },
    jsx: 'automatic',
    define: {'globalThis.mygo': desktop ? '{}' : 'undefined', 'process.env.NODE_ENV': '"production"'},
    format: 'esm', bundle: true, write: false,
  })
  const {render} = await import('data:text/javascript;base64,' + Buffer.from(outputFiles[0].contents).toString('base64'))
  return render
}

test('web vault controls offer an inline folder path without desktop actions', async () => {
  const render = await vaultRenderer(false)
  for (const [locale, label, submit] of [
    ['zh-CN', 'Markdown 或 Obsidian 文件夹路径', '打开并索引'],
    ['en', 'Markdown or Obsidian folder path', 'Open and index'],
  ]) {
    const html = render(locale, [])
    assert.ok(html.includes('<label>' + label + '<input'), locale)
    assert.match(html, /<input [^>]*required=""[^>]*value=""/)
    assert.ok(html.includes('disabled="">' + submit + '</button>'), locale)
    assert.doesNotMatch(html, /vault-create|vault-recent|CS329Z/)
  }
})

test('desktop vault controls default to Personal and offer all templates, the demo and recent vaults in both languages', async () => {
  const render = await vaultRenderer(true)
  for (const [locale, demo, names, title, labels] of [
    ['zh-CN', '体验 CS329Z 示例库', ['个人知识库', '项目与任务工作区', '科研与实验', 'CS329Z 课程学习'], '从列表移除（不删除本地文件）', ['从最近打开移除 Notes', '从最近打开移除 课程']],
    ['en', 'Try the CS329Z demo', ['Personal notes', 'Projects and tasks', 'Research and experiments', 'CS329Z course'], 'Remove from list (keeps local files)', ['Remove Notes from Recent', 'Remove 课程 from Recent']],
  ]) {
    const html = render(locale)
    assert.ok(render(locale, []).includes('>' + demo + '</button>'), locale)
    assert.ok(html.includes('>' + demo + '</button>'), locale)
    const presets = Array.from(html.matchAll(/<input type="radio"[^>]*><span>([^<]+)<\/span>/g))
    assert.deepEqual(presets.map(m => m[1]), names, locale)
    assert.deepEqual(presets.map(m => m[0].match(/value="([^"]+)"/)[1]), ['personal', 'workspace', 'research', 'cs329z'], locale)
    assert.deepEqual(presets.filter(m => m[0].includes('checked=')).map(m => m[1]), [names[0]], locale)
    assert.ok(!html.includes('vault-recent-row'), locale)

    // 当前库和其他库都应提供独立的移除按钮，只有当前库的打开按钮显示对勾。
    const recent = render(locale, ['/work/Notes', 'C:\\work\\课程'])
    const rows = Array.from(recent.matchAll(/<div class="vault-recent-row">(.*?)<\/div>/g), m => m[1])
    assert.equal(rows.length, 2, locale)
    for (const [i, row] of rows.entries()) {
      const buttons = Array.from(row.matchAll(/<button [^>]*>.*?<\/button>/g), m => m[0])
      assert.equal(buttons.length, 2, locale)
      const [open, remove] = buttons
      assert.ok(open.includes('aria-current="' + (i === 0) + '"'), locale)
      assert.equal(open.includes('<svg'), i === 0, locale)
      assert.ok(remove.includes('vault-recent-remove') && remove.includes('<svg'), locale)
      assert.ok(remove.includes('title="' + title + '"'), locale)
      assert.ok(remove.includes('aria-label="' + labels[i] + '"'), locale)
    }
    // 同名库仍显示完整路径，读屏也能通过路径区分两个移除按钮。
    const paths = ['/work/Notes', '/home/Notes']
    const duplicates = render(locale, paths)
    for (const path of paths) {
      assert.ok(duplicates.includes('<code>' + path + '</code>'), locale)
      assert.ok(duplicates.includes('aria-label="' + labels[0] + '" aria-description="' + path + '"'), locale)
    }
  }
})

test('settings keep MCP visible and expose advanced tabs on demand', async () => {
  const render = await vaultRenderer(true)
  const tabs = (tab, workbench) => Array.from(render('en', undefined, tab, workbench)
    .matchAll(/role="tab"[^>]*aria-label="([^"]+)"/g), m => m[1])
  const basic = ['Vault', 'Writing &amp; search', 'Appearance']
  assert.deepEqual(tabs('vault', false), [...basic, 'MCP'])
  assert.deepEqual(tabs('vault', true), [...basic, 'Machines &amp; terminals', 'MCP', 'Skill'])
  assert.deepEqual(tabs('machines', false), [...basic, 'Machines &amp; terminals', 'MCP'])
  assert.deepEqual(tabs('skill', false), [...basic, 'MCP', 'Skill'])
})

test('MCP setup offers direct registration on desktop and keeps copy actions on web', async () => {
  for (const desktop of [true, false]) {
    const render = await vaultRenderer(desktop)
    const html = render('zh-CN', undefined, 'mcp')
    assert.ok(html.includes('Claude Desktop'))
    assert.equal(html.includes('>一键写入配置</button>'), desktop)
    assert.match(html, /复制一键命令/)
    assert.match(html, /复制 JSON 配置/)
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

test('workbench mode is opt-in, persists across reloads and works without storage', async t => {
  globalThis.matchMedia = () => ({matches: true})
  globalThis.document = {documentElement: {dataset: {}}}
  const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  const values = new Map()
  Object.defineProperty(globalThis, 'localStorage', {configurable: true, value: {
    getItem: key => values.get(key),
    setItem: (key, value) => values.set(key, value),
  }})
  t.after(() => {
    delete globalThis.matchMedia
    delete globalThis.document
    if (original) Object.defineProperty(globalThis, 'localStorage', original)
    else delete globalThis.localStorage
  })
  const {useView} = await import('../src/store.ts?workbench')
  assert.equal(useView.getState().workbench, false)
  useView.getState().setWorkbench(true)
  assert.equal(values.get('wuwei.ui.workbench'), 'true')
  const reloaded = (await import('../src/store.ts?reload')).useView
  assert.equal(reloaded.getState().workbench, true)
  reloaded.getState().setWorkbench(false)
  assert.equal(values.get('wuwei.ui.workbench'), 'false')
  Object.defineProperty(globalThis, 'localStorage', {get() { throw new Error('storage denied') }})
  const denied = (await import('../src/store.ts?denied')).useView
  assert.equal(denied.getState().workbench, false)
  denied.getState().setWorkbench(true)
  assert.equal(denied.getState().workbench, true)
})

test('canvas preferences restore independently and still work without storage', async t => {
  const storage = new Map([['wuwei.canvas.grid', 'false']])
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
  assert.equal(storage.get('wuwei.canvas.graph'), 'false')
  useView.getState().setCanvasOption('labels', false)
  assert.equal(storage.get('wuwei.canvas.labels'), 'false')
  local.setItem = () => { throw new Error('storage disabled') }
  useView.getState().setCanvasOption('grid', true)
  assert.deepEqual(options(), [false, false, true, true])
})

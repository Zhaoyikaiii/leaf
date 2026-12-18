import test from 'node:test'
import assert from 'node:assert/strict'
import {english, singular} from '../src/locales/en.ts'
import {parseLanguage, resolveLanguage, setLanguage, tr} from '../src/i18n.ts'
import {herdrSummary, providerDetail, proxySummary} from '../src/agentLabels.ts'
import {shortcutKeys} from '../src/shortcuts.ts'

test('system language selects Simplified Chinese for Chinese locales and English otherwise', () => {
  assert.equal(parseLanguage('unexpected'), 'system')
  assert.equal(parseLanguage(null), 'system')
  for (const tag of ['zh', 'zh-CN', 'zh_Hans', 'zh-Hant-TW']) assert.equal(resolveLanguage('system', tag), 'zh-CN')
  for (const tag of ['en-US', 'de-DE', 'fr']) assert.equal(resolveLanguage('system', tag), 'en')
  assert.equal(resolveLanguage('zh-CN', 'en-CA'), 'zh-CN')
  assert.equal(resolveLanguage('en', 'zh-CN'), 'en')
})

test('every English message preserves the dynamic fields of the original', () => {
  const fields = (s) => (s.match(/\{\d+\}/g) || []).sort()
  for (const [source, translated] of Object.entries(english)) {
    assert.ok(translated.trim(), source)
    assert.deepEqual(fields(translated), fields(source), source)
    if (singular[source]) {
      const [index, one] = singular[source]
      assert.ok(fields(source).includes('{' + index + '}'), source)
      assert.deepEqual(fields(one), fields(source), source)
    }
  }
})

test('switching languages preserves paths, handles counts, and leaves external diagnostics alone', () => {
  const path = '我的笔记/{0} - $&.md'
  setLanguage('en')
  assert.equal(tr('关闭 {0}', path), 'Close ' + path)
  assert.equal(tr('{0} 篇', 1), '1 note')
  assert.equal(tr('{0} 篇', 0), '0 notes')
  assert.equal(tr('{0}，{1}，{2} 条关联', path, 'task', 1), path + ', task, 1 link')
  assert.equal(herdrSummary({available: false, summary: '未检测到 Herdr (hc)'}), 'Herdr (hc) not found')
  assert.equal(herdrSummary({available: true, summary: 'external error'}), 'external error')
  assert.equal(proxySummary({source: 'none'}), 'Direct connection')
  assert.equal(providerDetail({id: 'codex', available: true, command: '/bin/codex-acp'}), 'Found local codex-acp')
  setLanguage('zh-CN')
  assert.equal(tr('关闭 {0}', path), '关闭 ' + path)
  assert.equal(tr('{0} 篇', 2), '2 篇')
  assert.equal(proxySummary({source: 'none'}), '未检测到代理（直连）')
})

test('tile and navigation hints keep the platform shortcut when switching languages', () => {
  // 界面语言只决定文案，快捷键随系统变化；英文单复数只取决于卡片数。
  // 两种语言都按宽×高展示实际锁定值，按钮同时提示如何解锁。
  const sizeHints = {
    en: 'Pinned tile size (400×300), click to unlock',
    'zh-CN': '已锁定平铺尺寸（400×300），点击取消锁定',
  }
  const cases = [
    ['en', 'darwin', 2, 'Tile 2 note cards (⌥T)', 'Tile note cards', 'Click a wiki link / ⌥← · ⌥→'],
    ['en', 'win32', 1, 'Tile 1 note card (Alt+T)', 'Tile note cards', 'Click a wiki link / Alt+← · Alt+→'],
    ['zh-CN', 'darwin', 2, '平铺 2 张笔记卡片 (⌥T)', '平铺笔记卡片', '点正文双链 / ⌥← · ⌥→'],
    ['zh-CN', 'linux', 3, '平铺 3 张笔记卡片 (Alt+T)', '平铺笔记卡片', '点正文双链 / Alt+← · Alt+→'],
  ]
  for (const [locale, platform, count, title, label, history] of cases) {
    setLanguage(locale)
    const {tile, back, forward} = shortcutKeys(platform)
    assert.equal(tr('平铺 {0} 张笔记卡片 ({1})', count, tile), title)
    assert.equal(tr('平铺笔记卡片'), label)
    assert.equal(tr('已锁定平铺尺寸（{0}×{1}），点击取消锁定', 400, 300), sizeHints[locale])
    assert.equal(tr('点正文双链 / {0} · {1}', back, forward), history)
  }
})

test('web preference survives reload and follows browser changes only in system mode', async (t) => {
  const events = new EventTarget()
  const storage = new Map()
  globalThis.window = Object.assign(events, {navigator: {language: 'zh-CN'}})
  globalThis.localStorage = {getItem: k => storage.get(k), setItem: (k, v) => storage.set(k, v)}
  t.after(() => {delete globalThis.window; delete globalThis.localStorage})
  const web = await import('../src/i18n.ts?web')
  let updates = 0
  const unsubscribe = web.subscribeLanguage(() => updates++)
  assert.deepEqual(web.languageSnapshot(), {locale: 'zh-CN', preference: 'system'})
  web.setLanguage('en')
  assert.equal(storage.get('wuwei.language'), 'en')
  assert.deepEqual((await import('../src/i18n.ts?reload')).languageSnapshot(), {locale: 'en', preference: 'en'})
  events.dispatchEvent(new Event('languagechange'))
  assert.equal(updates, 1)
  web.setLanguage('system')
  assert.equal(web.getLocale(), 'zh-CN')
  events.navigator.language = 'en-US'
  events.dispatchEvent(new Event('languagechange'))
  assert.equal(web.getLocale(), 'en')
  events.dispatchEvent(Object.assign(new Event('storage'), {key: 'wuwei.language', newValue: 'zh-CN'}))
  assert.equal(web.getLocale(), 'zh-CN')
  unsubscribe()
  assert.equal(updates, 4)
  localStorage.setItem = () => {throw new Error('storage denied')}
  web.setLanguage('en')
  assert.equal(web.getLocale(), 'en')
})

test('desktop preference is saved through MyGo and can return to the system language', async () => {
  const app = await import('../src/i18n.ts?desktop')
  const saved = []
  app.connectDesktopLanguage('zh-CN', 'system', async preference => { saved.push(preference) })
  assert.equal(app.getLocale(), 'zh-CN')
  app.setLanguage('en')
  app.desktopLanguageChanged('en')
  assert.equal(app.tr('设置'), 'Settings')
  app.setLanguage('system')
  app.desktopLanguageChanged('zh-CN')
  assert.equal(app.tr('设置'), '设置')
  assert.deepEqual(saved, ['en', 'system'])
})

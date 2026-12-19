import {tr} from './i18n.ts'
import {LanguageSelect} from './Language'
import {palettes, type Palette, type Theme} from './palettes.ts'
import {useView} from './store'

export function Appearance() {
  const hint = tr('外观更改立即生效，自动保存在此设备上。')
  const themeNames = {system: tr('跟随系统'), light: tr('浅色'), dark: tr('深色')}
  const {theme, setTheme, palette, setPalette, graph, labels, grid, minimap, setCanvasOption, workbench, setWorkbench} = useView()
  return (
    <div id="settings-content" className="settings-pane" role="tabpanel" aria-label={tr('外观')}>
      <section className="appearance-mode">
        <h3>{tr('明暗模式')}</h3>
        <div role="group" aria-label={tr('明暗模式')}>
          {Object.entries(themeNames).map(([id, label]) => (
            <button key={id} title={hint} type="button" aria-pressed={id === theme} onClick={() => setTheme(id as Theme)}>{label}</button>
          ))}
        </div>
      </section>
      <LanguageSelect />
      <section className="workbench-option">
        <label>
          {tr('高级工作台模式')}
          <input type="checkbox" checked={workbench} aria-describedby="workbench-hint" onChange={e => setWorkbench(e.target.checked)} />
        </label>
        <p id="workbench-hint">{tr('显示工作流设计器、Herdr 终端、远端机器与 Skill 管理')}</p>
      </section>
      <section className="canvas-options">
        <h3>{tr('画布')}</h3>
        <label title={hint}><input type="checkbox" checked={graph} onChange={e => setCanvasOption('graph', e.target.checked)} />{tr('显示脑图')}</label>
        <label title={hint}><input type="checkbox" checked={labels} onChange={e => setCanvasOption('labels', e.target.checked)} />{tr('显示标题')}</label>
        <label title={hint}><input type="checkbox" checked={grid} onChange={e => setCanvasOption('grid', e.target.checked)} />{tr('背景点阵')}</label>
        <label title={hint}><input type="checkbox" checked={minimap} onChange={e => setCanvasOption('minimap', e.target.checked)} />{tr('导航缩略图')}</label>
      </section>
      <section className="palette-list" role="radiogroup" aria-label={tr('配色方案')}>
        <h3>{tr('配色方案')}</h3>
        {Object.entries(palettes).map(([id, label]) => (
          <label key={id} title={hint}>
            <input type="radio" name="palette" checked={id === palette} onChange={() => setPalette(id as Palette)} />
            {label}
            <span className="palette-sample" data-palette={id} aria-hidden="true">
              <i /><i /><i /><i /><i />
            </span>
          </label>
        ))}
      </section>
    </div>
  )
}

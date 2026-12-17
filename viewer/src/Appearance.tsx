import {tr} from './i18n.ts'
import {palettes, type Palette, type Theme} from './palettes.ts'

export function Appearance({theme, setTheme, palette, setPalette, themeNames}: {
  theme: Theme; setTheme: (theme: Theme) => void
  palette: Palette; setPalette: (palette: Palette) => void
  themeNames: Record<Theme, string>
}) {
  return (
    <div className="settings-pane" role="tabpanel" aria-label={tr('外观')}>
      <section className="appearance-mode">
        <h3>{tr('明暗模式')}</h3>
        <div role="group" aria-label={tr('明暗模式')}>
          {Object.entries(themeNames).map(([id, label]) => (
            <button key={id} type="button" aria-pressed={id === theme} onClick={() => setTheme(id as Theme)}>{label}</button>
          ))}
        </div>
      </section>
      <section className="palette-list" role="radiogroup" aria-label={tr('配色方案')}>
        <h3>{tr('配色方案')}</h3>
        {Object.entries(palettes).map(([id, label]) => (
          <label key={id}>
            <input type="radio" name="palette" checked={id === palette} onChange={() => setPalette(id as Palette)} />
            {label}
            <span className="palette-sample" data-palette={id} aria-hidden="true">
              <i /><i /><i /><i /><i />
            </span>
          </label>
        ))}
      </section>
      <p>{tr('外观更改立即生效，自动保存在此设备上。')}</p>
    </div>
  )
}

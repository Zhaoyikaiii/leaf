import {createRoot} from 'react-dom/client'
import {locale, onLocaleChange} from 'mygo-runtime'
import {native} from './api'
import {Desktop} from './mygo'
import {connectDesktopLanguage, desktopLanguageChanged, getLocale} from './i18n.ts'
import App from './App'
import 'katex/dist/katex.min.css'
import '@xterm/xterm/css/xterm.css'
import './style.css'

async function start() {
  if (native) {
    document.documentElement.dataset.desktop = 'true'
    const preference = await Desktop.language().catch(() => 'system')
    connectDesktopLanguage(locale(), preference, Desktop.setLanguage)
    onLocaleChange(desktopLanguageChanged)
  }
  document.documentElement.lang = getLocale()
  createRoot(document.getElementById('root')!).render(<App />)
}

void start()

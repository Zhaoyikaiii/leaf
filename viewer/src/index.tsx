import {createRoot} from 'react-dom/client'
import {QueryClient, QueryClientProvider} from '@tanstack/react-query'
import {initDesktopRuntime} from './desktop'
import {locale, onLocaleChange} from 'mygo-runtime'
import {native} from './api'
import {Desktop} from './mygo'
import {connectDesktopLanguage, desktopLanguageChanged, getLocale} from './i18n.ts'
import App from './App'
import 'katex/dist/katex.min.css'
import '@xterm/xterm/css/xterm.css'
import './style.css'

async function start() {
  initDesktopRuntime(document.documentElement)
  if (native) {
    const preference = await Desktop.language().catch(() => 'system')
    connectDesktopLanguage(locale(), preference, Desktop.setLanguage)
    onLocaleChange(desktopLanguageChanged)
  }
  document.documentElement.lang = getLocale()
  const client = new QueryClient({defaultOptions: {queries: {retry: false, networkMode: 'always'}}})
  createRoot(document.getElementById('root')!).render(<QueryClientProvider client={client}><App /></QueryClientProvider>)
}

void start()

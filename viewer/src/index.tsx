import {createRoot} from 'react-dom/client'
import {native} from './api'
import App from './App'
import 'katex/dist/katex.min.css'
import '@xterm/xterm/css/xterm.css'
import './style.css'

if (native) document.documentElement.dataset.desktop = 'true'
createRoot(document.getElementById('root')!).render(<App />)

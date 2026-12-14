import {useSyncExternalStore} from 'react'
import {languageSnapshot, parseLanguage, setLanguage, subscribeLanguage, tr} from './i18n.ts'

export const useLanguage = () => useSyncExternalStore(subscribeLanguage, languageSnapshot)

export function LanguageSelect() {
  const {preference} = useLanguage()
  return (
    <label className="language-select" title={tr('语言更改会立即生效')}>
      <span>{tr('语言')}</span>
      <select value={preference} onChange={(event) => setLanguage(parseLanguage(event.target.value))}>
        <option value="system">{tr('跟随系统语言')}</option>
        <option value="zh-CN" lang="zh-CN">简体中文</option>
        <option value="en" lang="en">English</option>
      </select>
    </label>
  )
}

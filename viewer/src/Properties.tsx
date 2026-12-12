import {useId, useMemo, useState, useRef, useEffect} from 'react'
import {useDesk} from './desk'
import {errorText} from './api'
import {frontmatter, suggestions, updateField, yamlDoc, type Property} from './vault'
import {allPropertyKeys, propertyRuleFor} from './queryBuilder'
import {Icon} from './Icon'

const hasWikiLink = (v: unknown) =>
  typeof v === 'string'
    ? /^\s*\[\[[^\]\n]+\]\]\s*$/.test(v)
    : Array.isArray(v) && v.length > 0 && v.every((item) => typeof item === 'string' && /^\s*\[\[[^\]\n]+\]\]\s*$/.test(item))

export function Field({
  name,
  value,
  change,
  entity = '',
  notePath = '',
  required = false,
}: {
  name: string
  value: unknown
  change: (value: unknown) => void
  entity?: string
  notePath?: string
  required?: boolean
}) {
  const {schema, nodes, info} = useDesk()
  const key = name.toLowerCase()
  const rule: Property | undefined = propertyRuleFor(schema, key, entity, notePath)
  const declared = schema.relations?.find((r) => r.name === key)
  const relation = !!declared || info.relations.includes(key) || hasWikiLink(value)
  const list = Array.isArray(value)
  const text = list ? value.join(', ') : String(value ?? '')
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => {
    if (input.current && document.activeElement !== input.current) input.current.value = text
  }, [text])
  const [query, setQuery] = useState('')
  const [show, setShow] = useState(false)
  const choices = useMemo(
    () =>
      relation && show
        ? suggestions(query, nodes, info.aliases)
            .filter((n) => !declared?.to || !declared.to.length || [declared.to].flat().includes(n.node_type || 'note'))
            .slice(0, 12)
        : [],
    [query, show, relation, declared, nodes, info]
  )
  if (relation)
    return (
      <div className="relation-picker">
        <div>
          {(list ? value : value ? [value] : []).map((v, i, all) => (
            <button type="button" key={i} onClick={() => change(list ? all.filter((_, j) => j !== i) : undefined)}>
              {String(v)} ×
            </button>
          ))}
        </div>
        <input
          aria-label={name}
          placeholder="搜索笔记…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onFocus={() => setShow(true)}
          onBlur={() => setShow(false)}
        />
        {show && choices.length > 0 && (
          <div className="relation-choices">
            {choices.map((n) => (
              <button
                type="button"
                key={n.path}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => {
                  const link = '[[/' + n.path + ']]'
                  change(list ? [...new Set([...value, link])] : !required && value ? [value, link] : link)
                  setQuery('')
                  setShow(false)
                }}
              >
                {n.title} <small>{n.path}</small>
              </button>
            ))}
          </div>
        )}
      </div>
    )
  if (rule?.type === 'boolean' || typeof value === 'boolean')
    return (
      <input
        aria-label={name}
        type="checkbox"
        role="switch"
        checked={value === true || value === 'true'}
        onChange={(e) => change(e.target.checked)}
      />
    )
  if (rule?.type === 'enum') {
    const values = rule.values || []
    const invalid = text !== '' && !values.includes(text)
    return (
      <select
        aria-label={name}
        required={required}
        className={invalid ? 'enum-invalid' : undefined}
        value={text}
        onChange={(e) => change(e.target.value)}
      >
        <option value="">请选择</option>
        {invalid && (
          <option value={text} disabled>
            ⚠ {text}（不在枚举中）
          </option>
        )}
        {values.map((v) => (
          <option key={v} value={v}>
            {v}
          </option>
        ))}
      </select>
    )
  }
  const numeric = rule?.type === 'number' || rule?.type === 'integer' || typeof value === 'number'
  const listField = list || name === 'tags' || name === 'aliases'
  return (
    <input
      aria-label={name}
      type={numeric ? 'number' : rule?.type === 'date' ? 'date' : 'text'}
      placeholder={listField ? '用逗号分隔' : rule?.type === 'datetime' ? '2026-01-01T00:00:00Z' : ''}
      required={required}
      min={rule?.min}
      max={rule?.max}
      step={rule?.type === 'integer' ? 1 : 'any'}
      ref={input}
      defaultValue={text}
      onChange={(e) => {
        const v = e.target.value
        change(
          numeric && v !== ''
            ? Number(v)
            : listField
              ? v
                  .split(/[,，]/)
                  .map((s) => s.trim())
                  .filter(Boolean)
              : v
        )
      }}
    />
  )
}

export function Properties({
  content,
  entity = '',
  notePath = '',
  change,
}: {
  content: string
  entity?: string
  notePath?: string
  change?: (next: string) => void
}) {
  const {schema, info, setIssue} = useDesk()
  const fieldList = useId()
  const source = frontmatter(content).source
  const parsed = useMemo(() => {
    try {
      const fields = yamlDoc(source).toJS({maxAliasCount: 30}) as Record<string, unknown>
      JSON.stringify(fields)
      return {fields}
    } catch (e) {
      return {error: errorText(e)}
    }
  }, [source])
  const [name, setName] = useState('')
  if (!parsed.fields) return <p className="inline-error">{parsed.error}</p>
  const fields = parsed.fields
  const options = [
    ...new Set([
      ...allPropertyKeys(schema),
      ...(schema.relations || []).map((r) => r.name),
      ...(schema.keys || []),
      ...info.relations,
      'tags',
      'aliases',
    ]),
  ].filter((k) => !Object.hasOwn(fields, k))
  function update(key: string, value: unknown) {
    try {
      change?.(updateField(content, key, value))
    } catch (e) {
      setIssue(errorText(e))
    }
  }
  return (
    <div className="properties">
      {Object.entries(fields).map(([key, value]) => (
        <div key={key} className="property-row">
          <span title={key}>{key}</span>
          {change &&
          (!value ||
            typeof value !== 'object' ||
            (Array.isArray(value) && value.every((v) => typeof v === 'string'))) ? (
            <Field name={key} entity={entity} notePath={notePath} value={value} change={(v) => update(key, v)} />
          ) : (
            <code>{typeof value === 'string' ? value : JSON.stringify(value)}</code>
          )}
          {change && (
            <button
              type="button"
              className="icon-button"
              aria-label={'移除 ' + key}
              onClick={() => update(key, undefined)}
            >
              <Icon name="close" />
            </button>
          )}
        </div>
      ))}
      {change && (
        <div className="property-row">
          <span>添加属性</span>
          <input
            aria-label="属性名称"
            placeholder="选择或输入名称"
            list={fieldList}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <datalist id={fieldList}>
            {options.map((k) => (
              <option key={k}>{k}</option>
            ))}
          </datalist>
          <button
            type="button"
            disabled={!name.trim() || Object.hasOwn(fields, name.trim())}
            className="text-button"
            onClick={() => {
              const k = name.trim()
              const low = k.toLowerCase()
              const r = propertyRuleFor(schema, low, entity, notePath)
              const isRel = schema.relations?.some((x) => x.name === low) || info.relations.includes(low)
              update(k, r?.default ?? (r?.type === 'boolean' ? false : isRel ? [] : ''))
              setName('')
            }}
          >
            ＋
          </button>
        </div>
      )}
    </div>
  )
}

import { useEffect, useMemo, useState } from 'react'
import { fetchAgentModels, type ModelCatalog } from '../loops/loopsApi'
import type { CLI } from './autoloopApi'

export const EFFORT_ORDER = ['low', 'medium', 'high', 'xhigh', 'max', 'ultra'] as const

export const EFFORT_LABEL: Record<string, string> = {
  low: 'Faible',
  medium: 'Moyen',
  high: 'Élevé',
  xhigh: 'Très élevé',
  max: 'Max',
  ultra: 'Ultra',
}

// What the engine applies when no effort is set on a Claude or Codex agent: each role
// has its own default (pkg/autoloop: runScout, runFix, runReview, runPlan). Antigravity
// takes no effort flag: its effort is the variant of the chosen model.
export const ROLE_EFFORT_LABEL = 'Selon le rôle'
export const ROLE_EFFORT_HINT =
  'Sans effort choisi, Atlas le règle selon le rôle : recherche Faible, correctif Moyen (Élevé après un échec ou pour une importance 5), relecture Moyen, plan Élevé. Un effort choisi vaut pour tous les rôles de l’agent, recherches comprises.'

export interface ModelGroup {
  key: string
  label: string
  fixedModelId?: string
  efforts: string[]
  variants?: Record<string, string>
  defaultEffort?: string
}

export interface ModelGrouping {
  groups: ModelGroup[]
  defaultEfforts: string[]
  defaultGroupKey: string | null
}

const AGY_ID_SUFFIX = /^(.+)-(low|medium|high|xhigh|max)$/
const AGY_LABEL_SUFFIX = /^(.+?)\s+\((Low|Medium|High|XHigh|Max)\)$/i
const CLAUDE_DEFAULT_EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max']
const CODEX_FALLBACK_EFFORTS = ['low', 'medium', 'high', 'xhigh']

function orderEfforts(list: Iterable<string>): string[] {
  const seen = new Set<string>()
  for (const e of list) {
    const norm = e.trim().toLowerCase()
    if (norm) seen.add(norm)
  }
  const rank = (e: string) => {
    const idx = EFFORT_ORDER.indexOf(e as (typeof EFFORT_ORDER)[number])
    return idx === -1 ? 99 : idx
  }
  return [...seen].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
}

export function parseAgyModelVariant(id: string, label: string): { baseId: string; baseLabel: string; effort: string } | null {
  const idMatch = id.match(AGY_ID_SUFFIX)
  if (!idMatch) return null
  const effort = idMatch[2].toLowerCase()
  const labelMatch = label.match(AGY_LABEL_SUFFIX)
  if (!labelMatch || labelMatch[2].toLowerCase() !== effort) return null
  return {
    baseId: idMatch[1],
    baseLabel: labelMatch[1].trim(),
    effort,
  }
}

export function buildModelGroups(cli: CLI, catalog?: ModelCatalog): ModelGrouping {
  const options = catalog?.options ?? []
  if (cli === 'agy') {
    const groups: ModelGroup[] = []
    const byKey = new Map<string, ModelGroup>()
    for (const opt of options) {
      const parsed = parseAgyModelVariant(opt.id, opt.label)
      if (!parsed) {
        const standalone: ModelGroup = {
          key: opt.id,
          label: opt.label,
          fixedModelId: opt.id,
          efforts: [],
        }
        groups.push(standalone)
        byKey.set(standalone.key, standalone)
        continue
      }
      let existing = byKey.get(parsed.baseId)
      if (!existing) {
        existing = {
          key: parsed.baseId,
          label: parsed.baseLabel,
          efforts: [],
          variants: {},
        }
        byKey.set(parsed.baseId, existing)
        groups.push(existing)
      }
      existing.variants![parsed.effort] = opt.id
      existing.efforts = orderEfforts([...existing.efforts, parsed.effort])
    }
    let defaultGroupKey: string | null = null
    if (catalog?.default) {
      for (const g of groups) {
        if (g.fixedModelId === catalog.default || Object.values(g.variants ?? {}).includes(catalog.default)) {
          defaultGroupKey = g.key
          break
        }
      }
    }
    const defaultGroup = defaultGroupKey ? byKey.get(defaultGroupKey) : undefined
    return {
      groups,
      defaultEfforts: defaultGroup?.efforts ?? [],
      defaultGroupKey,
    }
  }

  const groups: ModelGroup[] = options.map(opt => ({
    key: opt.id,
    label: opt.label,
    fixedModelId: opt.id,
    efforts:
      opt.efforts && opt.efforts.length > 0
        ? orderEfforts(opt.efforts)
        : cli === 'claude'
          ? [...CLAUDE_DEFAULT_EFFORTS]
          : [...CODEX_FALLBACK_EFFORTS],
    defaultEffort: opt.default_effort,
  }))
  const defaultGroupKey = catalog?.default || null
  const defaultGroup = defaultGroupKey ? groups.find(g => g.key === defaultGroupKey) : undefined
  const defaultEfforts =
    defaultGroup?.efforts ?? (cli === 'claude' ? [...CLAUDE_DEFAULT_EFFORTS] : [...CODEX_FALLBACK_EFFORTS])
  return { groups, defaultEfforts, defaultGroupKey }
}

export function resolveSelectionForPicker(
  cli: CLI,
  catalog: ModelCatalog | undefined,
  model: string,
  effort: string,
): {
  modelKey: string
  effortValue: string
  effortOptions: string[]
  effortDisabled: boolean
  customUnknownModel: boolean
} {
  const grouping = buildModelGroups(cli, catalog)
  const normEffort = effort.trim().toLowerCase()

  if (cli === 'agy') {
    if (!model) {
      const effortOptions = grouping.defaultEfforts
      return {
        modelKey: '',
        effortValue: normEffort && effortOptions.includes(normEffort) ? normEffort : '',
        effortOptions,
        effortDisabled: effortOptions.length === 0,
        customUnknownModel: false,
      }
    }
    const group = grouping.groups.find(
      g => g.fixedModelId === model || g.key === model || Object.values(g.variants ?? {}).includes(model),
    )
    if (!group) {
      return {
        modelKey: model,
        effortValue: '',
        effortOptions: [],
        effortDisabled: true,
        customUnknownModel: true,
      }
    }
    if (group.efforts.length === 0) {
      return {
        modelKey: group.key,
        effortValue: '',
        effortOptions: [],
        effortDisabled: true,
        customUnknownModel: false,
      }
    }
    const variantEffort = Object.entries(group.variants ?? {}).find(([, id]) => id === model)?.[0]
    const effortValue = variantEffort || (normEffort && group.efforts.includes(normEffort) ? normEffort : group.efforts[0])
    return {
      modelKey: group.key,
      effortValue,
      effortOptions: group.efforts,
      effortDisabled: false,
      customUnknownModel: false,
    }
  }

  const modelKey = model || ''
  if (!modelKey) {
    const effortOptions = grouping.defaultEfforts
    return {
      modelKey: '',
      effortValue: normEffort && effortOptions.includes(normEffort) ? normEffort : '',
      effortOptions,
      effortDisabled: effortOptions.length === 0,
      customUnknownModel: false,
    }
  }
  const group = grouping.groups.find(g => g.key === modelKey)
  const effortOptions =
    group?.efforts ?? (cli === 'claude' ? [...CLAUDE_DEFAULT_EFFORTS] : [...CODEX_FALLBACK_EFFORTS])
  return {
    modelKey,
    effortValue: normEffort && effortOptions.includes(normEffort) ? normEffort : '',
    effortOptions,
    effortDisabled: effortOptions.length === 0,
    customUnknownModel: Boolean(catalog && catalog.options.length > 0 && !group),
  }
}

export function applyModelChange(
  cli: CLI,
  catalog: ModelCatalog | undefined,
  nextModelKey: string,
  currentEffort: string,
): { model: string; effort: string } {
  const grouping = buildModelGroups(cli, catalog)
  const normEffort = currentEffort.trim().toLowerCase()

  if (cli === 'agy') {
    if (!nextModelKey) return { model: '', effort: '' }
    const group = grouping.groups.find(g => g.key === nextModelKey)
    if (!group) return { model: nextModelKey, effort: '' }
    if (group.efforts.length === 0) {
      return { model: group.fixedModelId || nextModelKey, effort: '' }
    }
    const preferred =
      (normEffort && group.efforts.includes(normEffort) && normEffort) ||
      (catalog?.default_effort && group.efforts.includes(catalog.default_effort) && catalog.default_effort) ||
      (group.efforts.includes('medium') ? 'medium' : group.efforts[0])
    return {
      model: group.variants?.[preferred] || nextModelKey,
      effort: preferred,
    }
  }

  if (!nextModelKey) {
    return {
      model: '',
      effort: normEffort && grouping.defaultEfforts.includes(normEffort) ? normEffort : '',
    }
  }
  const group = grouping.groups.find(g => g.key === nextModelKey)
  const supported = group?.efforts ?? (cli === 'claude' ? CLAUDE_DEFAULT_EFFORTS : CODEX_FALLBACK_EFFORTS)
  return {
    model: nextModelKey,
    effort: normEffort && supported.includes(normEffort) ? normEffort : '',
  }
}

export function applyEffortChange(
  cli: CLI,
  catalog: ModelCatalog | undefined,
  currentModel: string,
  nextEffort: string,
): { model: string; effort: string } {
  const normEffort = nextEffort.trim().toLowerCase()
  if (cli === 'agy') {
    const grouping = buildModelGroups(cli, catalog)
    const activeGroup = currentModel
      ? grouping.groups.find(
          g => g.key === currentModel || g.fixedModelId === currentModel || Object.values(g.variants ?? {}).includes(currentModel),
        )
      : grouping.groups.find(g => g.key === grouping.defaultGroupKey)

    if (!normEffort) {
      if (!currentModel || (grouping.defaultGroupKey && activeGroup?.key === grouping.defaultGroupKey)) {
        return { model: '', effort: '' }
      }
      return { model: currentModel, effort: '' }
    }
    const targetId = activeGroup?.variants?.[normEffort]
    if (targetId) return { model: targetId, effort: normEffort }
    return { model: currentModel, effort: '' }
  }
  return { model: currentModel, effort: normEffort }
}

export function formatAgentModelBadge(cli: CLI, model?: string, effort?: string): string {
  const m = (model || '').trim()
  const e = (effort || '').trim().toLowerCase()
  if (cli === 'agy') {
    if (m) return m
    return e ? EFFORT_LABEL[e] ?? e : ''
  }
  if (m && e) return `${m} · ${e}`
  if (m) return m
  if (e) return `effort ${EFFORT_LABEL[e] ?? e}`
  return ''
}

const catalogCache = new Map<string, ModelCatalog>()

export function clearModelCatalogCache() {
  catalogCache.clear()
}

export function useModelCatalog(cli: CLI, person: string, enabled = true): {
  catalog?: ModelCatalog
  loading: boolean
} {
  const key = `${cli}:${person}`
  const [catalog, setCatalog] = useState<ModelCatalog | undefined>(() => catalogCache.get(key))
  const [loading, setLoading] = useState(false)

  useEffect(() => {
    const cached = catalogCache.get(key)
    setCatalog(cached)
    if (!enabled) {
      setLoading(false)
      return
    }
    if (cached && !cached.error) {
      setLoading(false)
      return
    }
    const ctrl = new AbortController()
    setLoading(true)
    fetchAgentModels(cli, person, ctrl.signal)
      .then(cat => {
        if (ctrl.signal.aborted) return
        if (!cat.error) catalogCache.set(key, cat)
        setCatalog(cat)
        setLoading(false)
      })
      .catch(() => {
        if (!ctrl.signal.aborted) setLoading(false)
      })
    return () => ctrl.abort()
  }, [cli, person, enabled, key])

  return { catalog, loading }
}

const selectCls =
  'min-w-0 rounded-md border border-border bg-input px-2 py-1 text-[11px] text-foreground outline-none focus:border-primary disabled:opacity-50'

export function AgentModelPicker({
  cli,
  person,
  agentLabelText,
  model,
  effort,
  onChange,
  compact = false,
}: {
  cli: CLI
  person: string
  agentLabelText: string
  model: string
  effort: string
  onChange: (next: { model: string; effort: string }) => void
  compact?: boolean
}) {
  const { catalog, loading } = useModelCatalog(cli, person, true)
  const grouping = useMemo(() => buildModelGroups(cli, catalog), [cli, catalog])
  const resolved = useMemo(
    () => resolveSelectionForPicker(cli, catalog, model, effort),
    [cli, catalog, model, effort],
  )

  const defaultModelSuffix = catalog?.default_label || catalog?.default
  const defaultModelOption = defaultModelSuffix
    ? `Défaut du compte (${defaultModelSuffix})`
    : loading
      ? 'Défaut du compte (chargement…)'
      : 'Défaut du compte'

  // Claude and Codex always receive the role's effort, never the CLI's own default.
  const defaultEffortLabel =
    cli !== 'agy'
      ? ROLE_EFFORT_LABEL
      : catalog?.default_effort
        ? `Défaut (${EFFORT_LABEL[catalog.default_effort] ?? catalog.default_effort})`
        : 'Défaut'

  return (
    <div className={`flex flex-wrap items-center gap-1.5 ${compact ? '' : 'w-full'}`}>
      <select
        aria-label={`Modèle de ${agentLabelText}`}
        value={resolved.modelKey}
        onChange={e => onChange(applyModelChange(cli, catalog, e.target.value, effort))}
        className={`${selectCls} ${compact ? 'max-w-[190px]' : 'flex-1 basis-[170px]'}`}
      >
        <option value="">{defaultModelOption}</option>
        {resolved.customUnknownModel && resolved.modelKey && (
          <option value={resolved.modelKey}>{resolved.modelKey}</option>
        )}
        {grouping.groups.map(g => (
          <option key={g.key} value={g.key}>
            {g.label}
          </option>
        ))}
      </select>
      <select
        aria-label={`Effort de ${agentLabelText}`}
        value={resolved.effortValue}
        disabled={resolved.effortDisabled}
        title={cli !== 'agy' ? ROLE_EFFORT_HINT : undefined}
        onChange={e => onChange(applyEffortChange(cli, catalog, model, e.target.value))}
        className={`${selectCls} ${compact ? 'w-[120px]' : 'w-[136px]'}`}
      >
        {resolved.effortDisabled ? (
          <option value="">{loading && !catalog ? 'Effort…' : 'Effort fixe'}</option>
        ) : (
          <>
            {(cli !== 'agy' || resolved.modelKey === '') && <option value="">{defaultEffortLabel}</option>}
            {resolved.effortOptions.map(eff => (
              <option key={eff} value={eff}>
                {EFFORT_LABEL[eff] ?? eff}
              </option>
            ))}
          </>
        )}
      </select>
      {catalog?.error && (
        <span className="text-[10px] text-warning" title={catalog.error}>
          {catalog.error}
        </span>
      )}
    </div>
  )
}

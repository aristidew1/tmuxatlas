import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ModelCatalog } from '../loops/loopsApi'
import {
  AgentModelPicker,
  applyEffortChange,
  applyModelChange,
  buildModelGroups,
  clearModelCatalogCache,
  formatAgentModelBadge,
  resolveSelectionForPicker,
} from './AgentModelPicker'

const claudeCatalog: ModelCatalog = {
  default: 'opus',
  default_label: 'Opus (le plus récent)',
  default_effort: 'high',
  options: [
    { id: 'opus', label: 'Opus (le plus récent)', efforts: ['low', 'medium', 'high', 'xhigh', 'max'] },
    { id: 'sonnet', label: 'Sonnet (le plus récent)', efforts: ['low', 'medium', 'high', 'xhigh', 'max'] },
  ],
  source: 'test',
  fetched_at: '2026-11-28T12:00:00Z',
}

const codexCatalog: ModelCatalog = {
  default: 'gpt-6-luna',
  default_label: 'GPT-6-Luna',
  default_effort: 'xhigh',
  options: [
    { id: 'gpt-6-luna', label: 'GPT-6-Luna', efforts: ['low', 'medium', 'high', 'xhigh', 'max'], default_effort: 'medium' },
    { id: 'gpt-5.6-terra', label: 'GPT-5.6-Terra', efforts: ['low', 'medium', 'high', 'xhigh', 'max', 'ultra'], default_effort: 'medium' },
  ],
  source: 'test',
  fetched_at: '2026-11-28T12:00:00Z',
}

const agyCatalog: ModelCatalog = {
  default: 'gemini-4-hydrogen-high',
  default_label: 'Gemini 4 Hydrogen (High)',
  default_effort: 'high',
  options: [
    { id: 'gemini-4-neon-low', label: 'Gemini 4 Neon (Low)', default_effort: 'low' },
    { id: 'gemini-4-neon-medium', label: 'Gemini 4 Neon (Medium)', default_effort: 'medium' },
    { id: 'gemini-4-neon-high', label: 'Gemini 4 Neon (High)', default_effort: 'high' },
    { id: 'gemini-4-neon-xhigh', label: 'Gemini 4 Neon (XHigh)', default_effort: 'xhigh' },
    { id: 'gemini-4-hydrogen-medium', label: 'Gemini 4 Hydrogen (Medium)', default_effort: 'medium' },
    { id: 'gemini-4-hydrogen-high', label: 'Gemini 4 Hydrogen (High)', default_effort: 'high' },
    { id: 'gemini-pro-orchestrator-neon', label: 'Orchestrator (Neon)' },
  ],
  source: 'agy models',
  fetched_at: '2026-11-28T12:00:00Z',
}

describe('AgentModelPicker helpers & component', () => {
  beforeEach(() => {
    clearModelCatalogCache()
  })

  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('groups AGY effort-suffixed models and keeps fixed models standalone', () => {
    const grouped = buildModelGroups('agy', agyCatalog)
    expect(grouped.groups.map(g => g.key)).toEqual(['gemini-4-neon', 'gemini-4-hydrogen', 'gemini-pro-orchestrator-neon'])
    expect(grouped.groups[0].efforts).toEqual(['low', 'medium', 'high', 'xhigh'])
    expect(grouped.groups[0].variants?.xhigh).toBe('gemini-4-neon-xhigh')
    expect(grouped.groups[2].efforts).toEqual([])
    expect(grouped.defaultEfforts).toEqual(['medium', 'high'])
  })

  it('resolves AGY selection to exact model IDs and disables effort on fixed models', () => {
    expect(applyModelChange('agy', agyCatalog, 'gemini-4-neon', '')).toEqual({
      model: 'gemini-4-neon-high',
      effort: 'high',
    })
    expect(applyEffortChange('agy', agyCatalog, 'gemini-4-neon-high', 'xhigh')).toEqual({
      model: 'gemini-4-neon-xhigh',
      effort: 'xhigh',
    })
    expect(applyModelChange('agy', agyCatalog, 'gemini-pro-orchestrator-neon', 'xhigh')).toEqual({
      model: 'gemini-pro-orchestrator-neon',
      effort: '',
    })
    const fixedState = resolveSelectionForPicker('agy', agyCatalog, 'gemini-pro-orchestrator-neon', '')
    expect(fixedState.effortDisabled).toBe(true)
  })

  it('resets unsupported Codex effort when switching models', () => {
    expect(applyModelChange('codex', codexCatalog, 'gpt-6-luna', 'ultra')).toEqual({
      model: 'gpt-6-luna',
      effort: '',
    })
    expect(applyModelChange('codex', codexCatalog, 'gpt-5.6-terra', 'xhigh')).toEqual({
      model: 'gpt-5.6-terra',
      effort: 'xhigh',
    })
  })

  it('formats compact agent model badges per CLI', () => {
    expect(formatAgentModelBadge('claude', 'opus', 'xhigh')).toBe('opus · xhigh')
    expect(formatAgentModelBadge('codex', '', 'high')).toBe('effort Élevé')
    expect(formatAgentModelBadge('agy', 'gemini-4-neon-xhigh', 'xhigh')).toBe('gemini-4-neon-xhigh')
  })

  it('loads catalogs and emits changes for Claude, Codex, and AGY', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://x')
        const cli = url.searchParams.get('cli')
        const body = cli === 'claude' ? claudeCatalog : cli === 'codex' ? codexCatalog : agyCatalog
        return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }),
    )

    const onChange = vi.fn()
    const { rerender } = render(
      <AgentModelPicker cli="agy" person="Aris" agentLabelText="AGY · Aris" model="" effort="" onChange={onChange} />,
    )

    const modelSel = screen.getByLabelText('Modèle de AGY · Aris') as HTMLSelectElement
    await waitFor(() => expect([...modelSel.options].some(o => o.value === 'gemini-4-neon')).toBe(true))

    fireEvent.change(modelSel, { target: { value: 'gemini-4-neon' } })
    expect(onChange).toHaveBeenCalledWith({ model: 'gemini-4-neon-high', effort: 'high' })

    rerender(
      <AgentModelPicker cli="codex" person="Aris" agentLabelText="Codex · Aris" model="gpt-5.6-terra" effort="" onChange={onChange} />,
    )
    const codexEffort = screen.getByLabelText('Effort de Codex · Aris') as HTMLSelectElement
    await waitFor(() => expect([...codexEffort.options].some(o => o.value === 'ultra')).toBe(true))
    fireEvent.change(codexEffort, { target: { value: 'ultra' } })
    expect(onChange).toHaveBeenLastCalledWith({ model: 'gpt-5.6-terra', effort: 'ultra' })
  })
})

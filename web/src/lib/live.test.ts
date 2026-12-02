import { QueryObserver } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Projection, SnapshotEnvelope, StateEnvelope } from '../state/types'
import { applyLiveEnvelope, setLiveConnection } from './live'
import { isTopicLive } from './liveStatus'
import { queryClient, write } from './query'

function projection(metadata: Record<string, unknown>): Projection {
  return { hosts: {}, sessions: {}, windows: {}, panes: {}, tool_events: {}, activity: {}, health: {}, metadata }
}

function snapshot(metadata: Record<string, unknown>, instance = 'serveur-1'): SnapshotEnvelope {
  return { type: 'snapshot', schema_version: 1, instance_id: instance, revision: 1, state: projection(metadata) }
}

function delta(key: string, counters: Record<string, number>, instance = 'serveur-1'): StateEnvelope {
  return {
    type: 'delta', schema_version: 1, instance_id: instance, base_revision: 1, revision: 2,
    operations: [{ kind: 'set-metadata', key, metadata: counters }],
  }
}

/** Mounts a query the way a page does and counts how often the server is asked. */
function watch(key: readonly string[]) {
  const state = { reads: 0 }
  const observer = new QueryObserver(queryClient, {
    queryKey: key,
    queryFn: async () => ++state.reads,
  })
  const stop = observer.subscribe(() => {})
  return { state, stop }
}

const advance = (ms: number) => vi.advanceTimersByTimeAsync(ms)

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('live announcements', () => {
  it('lists the topics the server announces, and only while the connection is up', () => {
    expect(isTopicLive('autoloop')).toBe(false)
    applyLiveEnvelope(snapshot({ live: { autoloop: 0 }, 'live-admin': { sudo: 3 } }))
    expect(isTopicLive('autoloop')).toBe(true)
    expect(isTopicLive('sudo')).toBe(true)
    expect(isTopicLive('docker')).toBe(false)
    setLiveConnection('reconnecting')
    expect(isTopicLive('autoloop')).toBe(false)
  })

  it('keeps polling with a server that announces nothing', () => {
    applyLiveEnvelope(snapshot({ server: { version: 'ancien' } }))
    expect(isTopicLive('autoloop')).toBe(false)
  })

  it('reads a topic again when its counter moves, and leaves the others alone', async () => {
    applyLiveEnvelope(snapshot({ live: { autoloop: 1, loops: 4 } }))
    const autoloop = watch(['autoloop', 'list'])
    const journal = watch(['autoloop', 'journal', 'L1'])
    const loops = watch(['loops', 'list'])
    await advance(0)
    expect([autoloop.state.reads, journal.state.reads, loops.state.reads]).toEqual([1, 1, 1])

    applyLiveEnvelope(delta('live', { autoloop: 2, loops: 4 }))
    await advance(200)
    expect([autoloop.state.reads, journal.state.reads, loops.state.reads]).toEqual([2, 2, 1])
    autoloop.stop()
    journal.stop()
    loops.stop()
  })

  it('gives one refresh for a burst of announcements', async () => {
    applyLiveEnvelope(snapshot({ live: { autoloop: 1 } }))
    const page = watch(['autoloop', 'list'])
    await advance(0)
    for (let counter = 2; counter <= 6; counter++) applyLiveEnvelope(delta('live', { autoloop: counter }))
    await advance(200)
    expect(page.state.reads).toBe(2)
    page.stop()
  })

  it('waits for a write of this tab before reading again', async () => {
    applyLiveEnvelope(snapshot({ live: { autoloop: 1 } }))
    const page = watch(['autoloop', 'list'])
    await advance(0)
    let answer!: () => void
    const pending = write({ keys: [], apply: () => {}, send: () => new Promise<void>(resolve => (answer = resolve)) })
    await advance(0)
    applyLiveEnvelope(delta('live', { autoloop: 2 }))
    await advance(1000)
    expect(page.state.reads).toBe(1)
    answer()
    await pending
    await advance(200)
    expect(page.state.reads).toBe(2)
    page.stop()
  })

  it('does not wait for a command, which shows nothing in advance and may last', async () => {
    applyLiveEnvelope(snapshot({ live: { autoloop: 1 } }))
    const page = watch(['autoloop', 'list'])
    await advance(0)
    let answer!: () => void
    const merge = write({ keys: [], mark: 'merge', send: () => new Promise<void>(resolve => (answer = resolve)) })
    await advance(0)
    applyLiveEnvelope(delta('live', { autoloop: 2 }))
    await advance(200)
    expect(page.state.reads).toBe(2)
    answer()
    await merge
    page.stop()
  })

  it('reads everything again after a cut, and after a restart of the server', async () => {
    applyLiveEnvelope(snapshot({ live: { autoloop: 1 } }))
    const page = watch(['autoloop', 'list'])
    const other = watch(['docker', 'containers'])
    await advance(0)

    setLiveConnection('reconnecting')
    applyLiveEnvelope(snapshot({ live: { autoloop: 1 } }))
    await advance(0)
    expect([page.state.reads, other.state.reads]).toEqual([2, 2])

    setLiveConnection('reconnecting')
    applyLiveEnvelope(snapshot({ live: { autoloop: 0 } }, 'serveur-2'))
    await advance(0)
    expect([page.state.reads, other.state.reads]).toEqual([3, 3])
    page.stop()
    other.stop()
  })

  it('compares the counters of a snapshot sent on a connection that never dropped', async () => {
    // Accounts with the « user » role get a whole snapshot for each change.
    applyLiveEnvelope(snapshot({ live: { autoloop: 1, loops: 1 } }))
    const autoloop = watch(['autoloop', 'list'])
    const loops = watch(['loops', 'list'])
    await advance(0)
    applyLiveEnvelope(snapshot({ live: { autoloop: 1, loops: 2 } }))
    await advance(200)
    expect([autoloop.state.reads, loops.state.reads]).toEqual([1, 2])
    autoloop.stop()
    loops.stop()
  })
})

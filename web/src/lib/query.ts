/**
 * The data layer of the web app: one cache for everything read from the server, and writes that
 * do not make the screen wait.
 *
 * - `useData(key, load)` reads. A page opened again shows what the cache holds at once, then
 *   checks the server. The first element of a key is its topic (`autoloop`, `loops`, `docker`…):
 *   the server announces topics, `lib/live.ts` reads them again.
 * - `write({ apply, send, keys })` writes: `apply` changes the cache at once, `send` follows, and
 *   a refusal puts the cache back and reads the server again.
 * - `usePending(mark)` tells that a command (a merge, a deployment, a container action) is on its
 *   way: the result of a command is never guessed, only shown as « en cours ».
 */
import { QueryClient, focusManager, useQuery, type QueryKey, type UseQueryResult } from '@tanstack/react-query'
import { useSyncExternalStore } from 'react'
import { isTopicLive, useTopicLive } from './liveStatus'

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      // The hub is on the LAN or behind a tunnel: `navigator.onLine` says nothing useful.
      networkMode: 'always',
      retry: 1,
      retryDelay: 600,
      staleTime: 0,
      gcTime: 10 * 60_000,
      // While the server announces a topic, coming back to the tab has nothing to catch up.
      refetchOnWindowFocus: query => !isTopicLive(String(query.queryKey[0])),
      refetchOnReconnect: false,
    },
    mutations: { networkMode: 'always', retry: false },
  },
})

// A hidden tab reads nothing; coming back reads again what is not announced. The page is asked
// directly (`document.hidden`, `visibilityState`), as the rest of the app does.
focusManager.setEventListener(handleFocus => {
  const listener = () => handleFocus(!document.hidden && document.visibilityState !== 'hidden')
  document.addEventListener('visibilitychange', listener)
  return () => document.removeEventListener('visibilitychange', listener)
})
// The app has no QueryClientProvider (hooks receive the client directly), so the client is
// mounted here: this is what makes it hear the tab becoming visible again.
queryClient.mount()

export interface DataOptions<T> {
  enabled?: boolean
  /** Polling period while the server does not announce this topic (cut connection, older server). */
  poll?: number | false
  /**
   * Polling period kept even while the topic is announced, for what the server cannot announce
   * (metrics, a clock on the server side). Leave out for data that only changes through writes.
   */
  always?: number | false
  /** Shown until the first answer, without counting as loaded data. */
  placeholder?: T
  /** When the key changes, keep showing the data of the previous key until the new one arrives. */
  keepPrevious?: boolean
  /** How long the cache answers without asking the server again (default: asks on each mount). */
  staleTime?: number
  /** Keep out of the cache once nothing shows it (secrets, file contents). */
  volatile?: boolean
  retry?: boolean | number
}

/** Reads `key` with `load`, from the shared cache. */
export function useData<T>(key: QueryKey, load: (signal: AbortSignal) => Promise<T>, options: DataOptions<T> = {}): UseQueryResult<T, Error> {
  const live = useTopicLive(String(key[0]))
  const poll = options.poll ?? false
  const always = options.always ?? false
  const interval = live ? always : poll === false ? always : always === false ? poll : Math.min(poll, always)
  return useQuery<T, Error>(
    {
      queryKey: key,
      queryFn: ({ signal }) => load(signal),
      enabled: options.enabled,
      refetchInterval: interval,
      placeholderData: (options.keepPrevious ? (previous: T | undefined) => previous ?? options.placeholder : options.placeholder) as never,
      ...(options.staleTime !== undefined ? { staleTime: options.staleTime } : {}),
      ...(options.volatile ? { gcTime: 0 } : {}),
      ...(options.retry !== undefined ? { retry: options.retry } : {}),
    },
    queryClient,
  )
}

export const errorText = (error: unknown, fallback: string) => (error instanceof Error && error.message ? error.message : fallback)

/* ---------- Écritures en route ---------- */

let inFlight = 0
const marks = new Map<string, number>()
const markListeners = new Set<() => void>()
let marksVersion = 0

function emitMarks() {
  marksVersion++
  for (const listener of markListeners) listener()
}

function subscribeMarks(listener: () => void) {
  markListeners.add(listener)
  return () => {
    markListeners.delete(listener)
  }
}

/**
 * Optimistic writes of this tab the server has not answered yet: live.ts waits for them before
 * reading again, so that an outdated state never covers what was just shown. A command (a write
 * without `apply`) shows nothing in advance, and may last: it does not count.
 */
export const writesInFlight = () => inFlight

function mark(name: string, delta: 1 | -1) {
  const next = (marks.get(name) ?? 0) + delta
  if (next <= 0) marks.delete(name)
  else marks.set(name, next)
  emitMarks()
}

/** The commands on their way, by mark. */
export interface Pending {
  is(mark: string): boolean
  startsWith(prefix: string): boolean
  endsWith(suffix: string): boolean
  any: boolean
}

function readPending(): Pending {
  const names = [...marks.keys()]
  return {
    is: name => names.includes(name),
    startsWith: prefix => names.some(n => n.startsWith(prefix)),
    endsWith: suffix => names.some(n => n.endsWith(suffix)),
    any: names.length > 0,
  }
}

let pendingSnapshot: { version: number; value: Pending } = { version: -1, value: readPending() }

/** The marks of the writes on their way: `usePendingMarks().is('merge-L1')`. */
export function usePendingMarks(): Pending {
  return useSyncExternalStore(subscribeMarks, () => {
    if (pendingSnapshot.version !== marksVersion) pendingSnapshot = { version: marksVersion, value: readPending() }
    return pendingSnapshot.value
  })
}

export function usePending(name: string): boolean {
  return useSyncExternalStore(subscribeMarks, () => marks.has(name))
}

/* ---------- Écrire ---------- */

export interface WriteOptions<T> {
  /** The queries this write touches: cancelled before `apply`, read again after the answer. */
  keys: QueryKey[]
  /** The change on screen, applied at once. Leave out for a command whose result cannot be known. */
  apply?: () => void
  send: () => Promise<T>
  /** Puts the server's answer in the cache (runs before the queries are read again). */
  onSaved?: (result: T) => void
  onFailed?: (error: Error) => void
  /** Shown as « en cours » on the item while the write is on its way. */
  mark?: string
  /**
   * Writes with the same scope go one after the other, in the order they were asked. Keep a scope
   * to one object (a task, an agent) and to quick edits: a long command in a scope would hold back
   * everything asked after it.
   */
  scope?: string
  /** Do not read `keys` again after a success: `onSaved` already put the answer in the cache. */
  settled?: boolean
}

const queues = new Map<string, Promise<unknown>>()

/**
 * Sends a write without making the screen wait. Resolves with the server's answer, or rejects
 * with its refusal once the cache is back to what the server holds.
 */
export function write<T>(o: WriteOptions<T>): Promise<T> {
  let counted = Boolean(o.apply)
  if (counted) inFlight++
  // The server answered: this write no longer hides anything from the next read.
  const answered = () => {
    if (counted) inFlight--
    counted = false
  }
  if (o.mark) mark(o.mark, 1)
  let previous: [QueryKey, unknown][] = []
  let applied = false
  const prepare = async () => {
    // A read on its way would put the old state back over the new one: cancel it first.
    await Promise.all(o.keys.map(key => queryClient.cancelQueries({ queryKey: key })))
    if (o.apply) {
      previous = o.keys.flatMap(key => queryClient.getQueriesData({ queryKey: key }))
      o.apply()
      applied = true
    }
  }
  const run = async () => {
    try {
      const result = await o.send()
      answered()
      o.onSaved?.(result)
      if (!o.settled) for (const key of o.keys) void queryClient.invalidateQueries({ queryKey: key })
      return result
    } catch (cause) {
      const error = cause instanceof Error ? cause : new Error(String(cause))
      answered()
      if (applied) for (const [key, data] of previous) queryClient.setQueryData(key, data)
      for (const key of o.keys) void queryClient.invalidateQueries({ queryKey: key })
      o.onFailed?.(error)
      throw error
    }
  }
  // The screen changes now, whatever waits in the queue.
  const ready = prepare()
  const waitFor = o.scope ? (queues.get(o.scope) ?? Promise.resolve()) : Promise.resolve()
  const done = Promise.all([ready, waitFor.catch(() => undefined)]).then(run)
  if (o.scope) {
    const scope = o.scope
    const tail = done.catch(() => undefined)
    queues.set(scope, tail)
    void tail.then(() => {
      if (queues.get(scope) === tail) queues.delete(scope)
    })
  }
  const release = () => {
    answered()
    if (o.mark) mark(o.mark, -1)
  }
  done.then(release, release)
  return done
}

/** Changes what the cache holds for `key`, when it holds something. */
export function patch<T>(key: QueryKey, change: (current: T) => T) {
  queryClient.setQueryData<T>(key, current => (current === undefined ? current : change(current)))
}

/** For tests: an empty cache, a visible tab and no write on its way. */
export function resetQueryState() {
  queryClient.clear()
  focusManager.setFocused(undefined)
  inFlight = 0
  marks.clear()
  queues.clear()
  emitMarks()
}

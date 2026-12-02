import { describe, expect, it } from 'vitest'
import { patch, queryClient, write, writesInFlight } from './query'

interface Item {
  id: string
  name: string
}

const LIST = ['things', 'list'] as const

/** A promise the test resolves or rejects when it chooses. */
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const settle = () => new Promise(done => setTimeout(done, 0))

describe('write', () => {
  it('changes the cache before the server answers', async () => {
    queryClient.setQueryData<Item[]>(LIST, [{ id: 'a', name: 'ancien' }])
    const answer = deferred<void>()
    const done = write({
      keys: [LIST],
      apply: () => patch<Item[]>(LIST, list => list.map(item => ({ ...item, name: 'nouveau' }))),
      send: () => answer.promise,
    })
    await settle()
    expect(queryClient.getQueryData<Item[]>(LIST)?.[0].name).toBe('nouveau')
    expect(writesInFlight()).toBe(1)
    answer.resolve()
    await done
    expect(writesInFlight()).toBe(0)
  })

  it('puts the cache back when the server refuses, and hands the refusal over', async () => {
    queryClient.setQueryData<Item[]>(LIST, [{ id: 'a', name: 'ancien' }])
    const failures: string[] = []
    const done = write({
      keys: [LIST],
      apply: () => patch<Item[]>(LIST, () => []),
      send: async () => {
        throw new Error('refusé')
      },
      onFailed: error => failures.push(error.message),
    })
    await expect(done).rejects.toThrow('refusé')
    expect(queryClient.getQueryData<Item[]>(LIST)).toEqual([{ id: 'a', name: 'ancien' }])
    expect(failures).toEqual(['refusé'])
    expect(writesInFlight()).toBe(0)
  })

  it('sends the writes of one scope one after the other, in the order asked', async () => {
    const order: string[] = []
    const first = deferred<void>()
    const one = write({ keys: [LIST], scope: 'item-a', send: () => (order.push('one'), first.promise) })
    const two = write({ keys: [LIST], scope: 'item-a', send: async () => void order.push('two') })
    const other = write({ keys: [LIST], scope: 'item-b', send: async () => void order.push('other') })
    await other
    expect(order).toEqual(['one', 'other'])
    first.resolve()
    await Promise.all([one, two])
    expect(order).toEqual(['one', 'other', 'two'])
  })

  it('still sends the next write of a scope after a refusal', async () => {
    const sent: string[] = []
    const one = write({ keys: [LIST], scope: 's', send: async () => Promise.reject(new Error('non')) })
    const two = write({ keys: [LIST], scope: 's', send: async () => void sent.push('two') })
    await expect(one).rejects.toThrow('non')
    await two
    expect(sent).toEqual(['two'])
  })

  it('shows every optimistic change at once, even behind a write still on its way', async () => {
    queryClient.setQueryData<Item[]>(LIST, [{ id: 'a', name: 'un' }])
    const first = deferred<void>()
    const one = write({ keys: [LIST], scope: 's', send: () => first.promise })
    const two = write({
      keys: [LIST],
      scope: 's',
      apply: () => patch<Item[]>(LIST, list => [...list, { id: 'b', name: 'deux' }]),
      send: async () => undefined,
    })
    await settle()
    expect(queryClient.getQueryData<Item[]>(LIST)).toHaveLength(2)
    first.resolve()
    await Promise.all([one, two])
  })

  it('lets the answer of the server replace what was guessed', async () => {
    queryClient.setQueryData<Item[]>(LIST, [{ id: 'a', name: 'ancien' }])
    await write<Item>({
      keys: [LIST],
      settled: true,
      apply: () => patch<Item[]>(LIST, list => list.map(item => ({ ...item, name: 'deviné' }))),
      send: async () => ({ id: 'a', name: 'du serveur' }),
      onSaved: saved => queryClient.setQueryData<Item[]>(LIST, [saved]),
    })
    expect(queryClient.getQueryData<Item[]>(LIST)).toEqual([{ id: 'a', name: 'du serveur' }])
  })
})

import { afterEach, beforeEach, vi } from 'vitest'

/**
 * A fixed instant for tests that show a relative time ("il y a 10 s", "dans 2 h"). Read
 * from the real clock, such a time drifts while a slow or busy machine runs the test,
 * and the assertion fails one second later.
 */
export const FIXED_NOW_MS = Date.UTC(2026, 5, 15, 10, 0, 0)

/**
 * freezeClock stops Date at `at` for each test of the calling file. Only Date is
 * faked: timers stay real, so waitFor and findBy keep working.
 */
export function freezeClock(at = FIXED_NOW_MS) {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(at)
  })
  afterEach(() => {
    vi.useRealTimers()
  })
}

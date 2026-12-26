import { vi } from 'vitest'

// The messages held on their way to piko, every case of pikoHeldWords.test.tsx
// again, with the Studio answering a person signed in: they are kept under
// that person's name (keptByPerson.ts), and go as before.
vi.hoisted(() => { (globalThis as { heldAs?: string }).heldAs = 'alex' })

await import('./pikoHeldWords.test')

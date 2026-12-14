import { get } from './api'

export type Pow = { challenge: string; nonce: string }

/** a solved human check: a challenge from the platform, its work done in a worker (about a second) */
export async function solvePow(): Promise<Pow> {
  const { challenge, bits } = await get<{ challenge: string; bits: number }>('/captcha')
  const w = new Worker(new URL('./pow.worker.ts', import.meta.url), { type: 'module' })
  try {
    const nonce = await new Promise<string>((ok, fail) => {
      w.onmessage = e => ok(e.data as string)
      w.onerror = fail
      w.postMessage({ challenge, bits })
    })
    return { challenge, nonce }
  } finally {
    w.terminate()
  }
}

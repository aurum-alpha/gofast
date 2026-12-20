import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  ApiFailure,
  apiFetch,
  apiJSON,
  failureText,
  hasStatus,
  isProblemOf,
  readFailure,
} from './api'
import { saveConfig } from './config'
import { loadProviderGuides, type ProviderStatus } from './guideLoad'
import { ABOUT_BLANK, PROBLEM_TYPE_BASE } from './problemTypes'

const REQUEST_ID = '01985a3c-7d2e-7c41-9b0f-3a5d2e8c1f47'

type Document = {
  type: string
  title: string
  status: number
  detail: string
  request_id: string
  [member: string]: unknown
}

function staleRevision(words: { title: string; detail: string }): Document {
  return {
    type: `${PROBLEM_TYPE_BASE}/stale-revision`,
    title: words.title,
    status: 409,
    detail: words.detail,
    request_id: REQUEST_ID,
  }
}

function problemResponse(doc: Document): Response {
  return new Response(JSON.stringify(doc), {
    status: doc.status,
    headers: {
      'Content-Type': 'application/problem+json',
      'X-Request-Id': doc.request_id,
    },
  })
}

/** Answers every request with what `answer` builds, and records the calls. */
function serve(answer: (url: string) => Response) {
  const calls: { url: string; init?: RequestInit }[] = []
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
    calls.push({ url, init })
    return Promise.resolve(answer(url))
  })
  return calls
}

async function failureOf(run: () => Promise<unknown>): Promise<ApiFailure> {
  try {
    await run()
  } catch (err: unknown) {
    if (err instanceof ApiFailure) return err
    throw err
  }
  throw new Error('the request did not fail')
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('readFailure', () => {
  it('reads a problem document into one typed failure', async () => {
    const failure = await readFailure(
      problemResponse({
        type: `${PROBLEM_TYPE_BASE}/invalid-request`,
        title: 'Invalid request',
        status: 422,
        detail: 'limit must be a whole number from 1 to 500',
        instance: '/api/proxy/events',
        request_id: REQUEST_ID,
        errors: [
          { field: 'limit', rule: 'format', message: 'must be a number' },
        ],
        retry_in: 'PT5S',
      }),
    )

    expect(failure).toBeInstanceOf(ApiFailure)
    expect(failure.status).toBe(422)
    expect(failure.type).toBe(`${PROBLEM_TYPE_BASE}/invalid-request`)
    expect(failure.code).toBe('invalid-request')
    expect(failure.title).toBe('Invalid request')
    expect(failure.detail).toBe('limit must be a whole number from 1 to 500')
    expect(failure.requestId).toBe(REQUEST_ID)
    expect(failure.errors).toEqual([
      { field: 'limit', rule: 'format', message: 'must be a number' },
    ])
    // Only what the type adds: the envelope's own members are not repeated.
    expect(failure.members).toEqual({ retry_in: 'PT5S' })
  })

  it('takes the request id from the header where the body has none', async () => {
    const failure = await readFailure(
      new Response('upstream timed out', {
        status: 504,
        statusText: 'Gateway Timeout',
        headers: { 'X-Request-Id': REQUEST_ID },
      }),
    )
    expect(failure.requestId).toBe(REQUEST_ID)
  })

  it('handles a type it does not list by its status, and shows its detail', async () => {
    const failure = await readFailure(
      problemResponse({
        type: `${PROBLEM_TYPE_BASE}/a-type-added-after-this-client-shipped`,
        title: 'Something new',
        status: 409,
        detail: 'The thing this client has not heard of happened.',
        request_id: REQUEST_ID,
      }),
    )

    expect(isProblemOf(failure, 'stale-revision')).toBe(false)
    expect(isProblemOf(failure, 'refresh-in-progress')).toBe(false)
    expect(hasStatus(failure, 409)).toBe(true)
    expect(failure.code).toBe('a-type-added-after-this-client-shipped')
    expect(failureText(failure)).toBe(
      'The thing this client has not heard of happened. ' +
        `Reference: a-type-added-after-this-client-shipped · request ${REQUEST_ID}`,
    )
  })

  it.each([
    [
      'an HTML error page',
      new Response('<html><body><h1>Bad Gateway</h1></body></html>', {
        status: 502,
        statusText: 'Bad Gateway',
        headers: { 'Content-Type': 'text/html' },
      }),
      502,
      'The server answered 502 Bad Gateway without saying why.',
    ],
    [
      'plain text',
      new Response('stream not found\n', {
        status: 404,
        statusText: 'Not Found',
        headers: { 'Content-Type': 'text/plain; charset=utf-8' },
      }),
      404,
      'The server answered 404 Not Found without saying why.',
    ],
    [
      'JSON that is not a problem document',
      new Response(JSON.stringify({ message: 'nope' }), {
        status: 500,
        statusText: 'Internal Server Error',
        headers: { 'Content-Type': 'application/json' },
      }),
      500,
      'The server answered 500 Internal Server Error without saying why.',
    ],
    [
      'a problem media type over a body that does not parse',
      new Response('{"type": ', {
        status: 500,
        headers: { 'Content-Type': 'application/problem+json' },
      }),
      500,
      'The server answered 500 without saying why.',
    ],
    [
      'a problem media type over a body that is not an object',
      new Response('["a", "b"]', {
        status: 400,
        headers: { 'Content-Type': 'application/problem+json' },
      }),
      400,
      'The server answered 400 without saying why.',
    ],
    [
      'no body at all',
      new Response(null, { status: 503 }),
      503,
      'The server answered 503 without saying why.',
    ],
  ])(
    'still gives a failure for %s',
    async (_name, response, status, detail) => {
      const failure = await readFailure(response)

      expect(failure).toBeInstanceOf(ApiFailure)
      expect(failure.status).toBe(status)
      expect(failure.type).toBe(ABOUT_BLANK)
      expect(failure.code).toBe(`HTTP ${status}`)
      expect(failure.detail).toBe(detail)
      expect(failure.errors).toEqual([])
      expect(hasStatus(failure, status)).toBe(true)
      expect(failureText(failure)).toBe(`${detail} Reference: HTTP ${status}`)
    },
  )

  it('drops a field error that names no field or no rule', async () => {
    const failure = await readFailure(
      problemResponse({
        type: `${PROBLEM_TYPE_BASE}/invalid-request`,
        title: 'Invalid request',
        status: 422,
        detail: 'two settings were refused',
        request_id: REQUEST_ID,
        errors: [
          { field: 'groups[0].name', rule: 'required', message: 'is empty' },
          { rule: 'required', message: 'no field' },
          { field: 'x', message: 'no rule' },
          'not an entry',
        ],
      }),
    )
    expect(failure.errors).toEqual([
      { field: 'groups[0].name', rule: 'required', message: 'is empty' },
    ])
  })
})

describe('apiFetch', () => {
  it('hands back a response that succeeded', async () => {
    serve(() => Response.json({ revision: 'r2' }))
    await expect(apiJSON('/api/config')).resolves.toEqual({ revision: 'r2' })
  })

  it('throws a failed response as an ApiFailure', async () => {
    serve(() =>
      problemResponse({
        type: ABOUT_BLANK,
        title: 'Not Found',
        status: 404,
        detail: 'no route answers /api/nowhere',
        request_id: REQUEST_ID,
      }),
    )

    const failure = await failureOf(() => apiFetch('/api/nowhere'))
    expect(failure.status).toBe(404)
    expect(failure.type).toBe(ABOUT_BLANK)
    expect(failure.code).toBe('HTTP 404')
    expect(failureText(failure)).toBe(
      `no route answers /api/nowhere Reference: HTTP 404 · request ${REQUEST_ID}`,
    )
  })

  it('gives a request that got no answer a failure with status 0', async () => {
    vi.stubGlobal('fetch', () => Promise.reject(new TypeError('fetch failed')))

    const failure = await failureOf(() => apiFetch('/api/config'))
    expect(failure.status).toBe(0)
    expect(failure.code).toBe('')
    expect(failure.requestId).toBe('')
    // Nothing to quote: no code and no request id, so no reference.
    expect(failureText(failure)).toBe(failure.detail)
  })

  it('rethrows a cancelled request as it is', async () => {
    const aborted = new DOMException('The operation was aborted', 'AbortError')
    vi.stubGlobal('fetch', () => Promise.reject(aborted))

    await expect(apiFetch('/api/config')).rejects.toBe(aborted)
  })
})

describe('failureText', () => {
  it('shows the detail whole, then the code and the request id', () => {
    const failure = new ApiFailure({
      status: 502,
      type: `${PROBLEM_TYPE_BASE}/mail-not-sent`,
      title: 'Mail not sent',
      detail: 'The mail server refused the sign-in.',
      requestId: REQUEST_ID,
      errors: [],
      members: {},
    })
    expect(failureText(failure)).toBe(
      `The mail server refused the sign-in. Reference: mail-not-sent · request ${REQUEST_ID}`,
    )
  })

  it('lists every refused field when more than one was refused', () => {
    const failure = new ApiFailure({
      status: 422,
      type: `${PROBLEM_TYPE_BASE}/invalid-request`,
      title: 'Invalid request',
      detail: '2 settings were refused.',
      requestId: '',
      errors: [
        { field: 'a', rule: 'required', message: 'a is required.' },
        { field: 'b', rule: 'format', message: 'b is not a duration.' },
      ],
      members: {},
    })
    expect(failureText(failure)).toBe(
      '2 settings were refused. a is required. b is not a duration. Reference: invalid-request',
    )
  })

  it('shows anything that is not an API failure as it is', () => {
    expect(failureText(new Error('Headers: one per line'))).toBe(
      'Headers: one per line',
    )
    expect(failureText('plain')).toBe('plain')
  })
})

// The service rewords title, detail and messages freely. Swapping them must
// leave the client on the same branch, marking the same fields and making the
// same next request.
describe('with the words swapped', () => {
  const asShipped = { title: 'Stale revision', detail: 'config changed.' }
  const swapped = { title: 'Zzz', detail: 'Lorem ipsum dolor sit amet.' }

  it('a lost save is still a lost save', async () => {
    const branches: boolean[] = []
    for (const words of [asShipped, swapped]) {
      serve(() => problemResponse(staleRevision(words)))
      const failure = await failureOf(() =>
        saveConfig('r1', [{ path: 'refresh.interval', value: '1h' }]),
      )
      branches.push(isProblemOf(failure, 'stale-revision'))
      expect(failure.code).toBe('stale-revision')
      expect(failure.status).toBe(409)
      expect(failure.requestId).toBe(REQUEST_ID)
    }
    expect(branches).toEqual([true, true])
  })

  it('the same fields are marked', async () => {
    const marked: { field: string; rule: string }[][] = []
    for (const message of ['must be a duration such as 30m', 'Zzz']) {
      const failure = await readFailure(
        problemResponse({
          type: `${PROBLEM_TYPE_BASE}/invalid-request`,
          title: message,
          status: 422,
          detail: message,
          request_id: REQUEST_ID,
          errors: [{ field: 'refresh.interval', rule: 'format', message }],
        }),
      )
      marked.push(failure.errors.map(({ field, rule }) => ({ field, rule })))
    }
    expect(marked[0]).toEqual([{ field: 'refresh.interval', rule: 'format' }])
    expect(marked[1]).toEqual(marked[0])
  })

  it('a provider with no guide is still empty, and the next one is still asked', async () => {
    const outcomes: { phases: string[]; asked: string[] }[] = []
    for (const detail of ['provider "lg" has no guide yet', 'Zzz']) {
      const calls = serve((url) =>
        url.startsWith('/api/guide/lg.xml')
          ? problemResponse({
              type: `${PROBLEM_TYPE_BASE}/resource-not-found`,
              title: detail,
              status: 404,
              detail,
              request_id: REQUEST_ID,
            })
          : new Response('<tv></tv>', {
              headers: { 'Content-Type': 'application/xml' },
            }),
      )
      let last: ProviderStatus[] = []
      await loadProviderGuides(['lg', 'roku'], new Map(), new Set(), {
        signal: new AbortController().signal,
        onStatuses: (statuses) => {
          last = statuses
        },
        onProviderRows: () => {},
      })
      outcomes.push({
        phases: last.map((status) => status.phase),
        asked: calls.map((call) => call.url),
      })
    }
    expect(outcomes[0].phases[0]).toBe('empty')
    expect(outcomes[0].asked).toEqual([
      '/api/guide/lg.xml?includeAll=true',
      '/api/guide/roku.xml?includeAll=true',
    ])
    expect(outcomes[1]).toEqual(outcomes[0])
  })
})

describe('the client sources', () => {
  const sources = import.meta.glob<string>('../**/*.{ts,tsx}', {
    query: '?raw',
    import: 'default',
    eager: true,
  })

  it('call fetch in one place, the api module', () => {
    const callers = Object.entries(sources)
      .filter(([path]) => !/\.test\.tsx?$/.test(path))
      .filter(([, source]) => /(?<![A-Za-z0-9_.])fetch\(/.test(source))
      .map(([path]) => path)

    expect(Object.keys(sources).length).toBeGreaterThan(20)
    expect(callers).toEqual(['./api.ts'])
  })
})

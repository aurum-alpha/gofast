/**
 * The one place this client talks to the API and the one place it reads a
 * failure.
 *
 * Every request goes through apiFetch. A failed one is thrown as an
 * ApiFailure: the status, the problem type, the refused fields, the request
 * id and the words to show. Callers branch on `type` or `status` and never on
 * the words: the service rewords `title` and `detail` freely, and nothing
 * here or in a page compares, searches, splits or trims them.
 */

import { ABOUT_BLANK, problemType, type ProblemSlug } from './problemTypes'

const PROBLEM_MEDIA_TYPE = 'application/problem+json'
const REQUEST_ID_HEADER = 'X-Request-Id'

/** The members every problem document has; anything else is carried by its type. */
const ENVELOPE_MEMBERS = new Set([
  'type',
  'title',
  'status',
  'detail',
  'instance',
  'request_id',
  'errors',
])

/** One refused input. Branch on `field` and `rule`; `message` is for showing. */
export type FieldError = {
  field: string
  rule: string
  message: string
}

type FailureParts = {
  status: number
  type: string
  title: string
  detail: string
  requestId: string
  errors: FieldError[]
  members: Record<string, unknown>
}

/** A request that did not succeed, as one typed value. */
export class ApiFailure extends Error {
  /** The HTTP status; 0 when no answer arrived. */
  readonly status: number
  /** The problem type; about:blank where the answer named none. */
  readonly type: string
  /** The class's name, the same for every failure of the type. */
  readonly title: string
  /** What happened this time, in the service's words. Shown, never parsed. */
  readonly detail: string
  /** Names the request in the service's log; '' where the answer had none. */
  readonly requestId: string
  /** The refused fields of an invalid request; empty otherwise. */
  readonly errors: FieldError[]
  /** The members the type adds to the document. */
  readonly members: Record<string, unknown>

  constructor(parts: FailureParts) {
    super(parts.detail)
    this.name = 'ApiFailure'
    this.status = parts.status
    this.type = parts.type
    this.title = parts.title
    this.detail = parts.detail
    this.requestId = parts.requestId
    this.errors = parts.errors
    this.members = parts.members
  }

  /**
   * The short form of the type, for a person to quote: its slug, or the
   * status where the type is about:blank.
   */
  get code(): string {
    return slugOf(this.type) ?? (this.status > 0 ? `HTTP ${this.status}` : '')
  }
}

/**
 * fetch, with every failure thrown as an ApiFailure. A cancelled request is
 * rethrown as it is, so a caller that aborted can tell.
 */
export async function apiFetch(
  input: string,
  init?: RequestInit,
): Promise<Response> {
  let res: Response
  try {
    res = await fetch(input, init)
  } catch (err: unknown) {
    if (isAbort(err)) throw err
    throw new ApiFailure({
      status: 0,
      type: ABOUT_BLANK,
      title: 'No answer',
      detail:
        'The server could not be reached. Check that it is running, then try again.',
      requestId: '',
      errors: [],
      members: {},
    })
  }
  if (!res.ok) throw await readFailure(res)
  return res
}

/** apiFetch for an endpoint that answers JSON. */
export async function apiJSON<T>(
  input: string,
  init?: RequestInit,
): Promise<T> {
  const res = await apiFetch(input, init)
  return (await res.json()) as T
}

/** The init of a request that sends a JSON body. */
export function jsonBody(method: 'POST' | 'PUT', body: unknown): RequestInit {
  return {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  }
}

/**
 * Reads a failed response. A problem document gives its type, words, request
 * id and field errors. Any other body (a proxy's error page, plain text)
 * still gives a failure, by status alone: its text is not shown, because
 * nothing says it was written for a person.
 */
export async function readFailure(res: Response): Promise<ApiFailure> {
  const headerId = res.headers.get(REQUEST_ID_HEADER) ?? ''
  const fallback = `The server answered ${statusLine(res)} without saying why.`

  const body = isProblem(res) ? await readJSON(res) : null
  if (!isRecord(body)) {
    return new ApiFailure({
      status: res.status,
      type: ABOUT_BLANK,
      title: res.statusText,
      detail: fallback,
      requestId: headerId,
      errors: [],
      members: {},
    })
  }
  return new ApiFailure({
    status: res.status,
    type: text(body.type) || ABOUT_BLANK,
    title: text(body.title) || res.statusText,
    detail: text(body.detail) || fallback,
    requestId: text(body.request_id) || headerId,
    errors: fieldErrors(body.errors),
    members: Object.fromEntries(
      Object.entries(body).filter(([name]) => !ENVELOPE_MEMBERS.has(name)),
    ),
  })
}

/** Whether err is a failure of one type this client knows. */
export function isProblemOf(
  err: unknown,
  slug: ProblemSlug,
): err is ApiFailure {
  return err instanceof ApiFailure && err.type === problemType(slug)
}

/** Whether err is a failure answered with this status. */
export function hasStatus(err: unknown, status: number): err is ApiFailure {
  return err instanceof ApiFailure && err.status === status
}

/**
 * The one way a failure is shown: what the service said, whole, then the code
 * and the request id as a reference a person can quote.
 */
export function failureText(err: unknown): string {
  if (!(err instanceof ApiFailure)) {
    return err instanceof Error ? err.message : String(err)
  }
  const said = [err.detail]
  if (err.errors.length > 1) {
    for (const e of err.errors) said.push(e.message)
  }
  const reference = [
    err.code,
    err.requestId ? `request ${err.requestId}` : '',
  ].filter((part) => part !== '')
  if (reference.length === 0) return said.join(' ')
  return `${said.join(' ')} Reference: ${reference.join(' · ')}`
}

function isAbort(err: unknown): boolean {
  return err instanceof Error && err.name === 'AbortError'
}

function isProblem(res: Response): boolean {
  const mediaType = (res.headers.get('Content-Type') ?? '')
    .split(';')[0]
    .trim()
    .toLowerCase()
  return mediaType === PROBLEM_MEDIA_TYPE
}

async function readJSON(res: Response): Promise<unknown> {
  try {
    return (await res.json()) as unknown
  } catch {
    return null
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function text(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function fieldErrors(value: unknown): FieldError[] {
  if (!Array.isArray(value)) return []
  const out: FieldError[] = []
  for (const entry of value as unknown[]) {
    if (!isRecord(entry)) continue
    const field = text(entry.field)
    const rule = text(entry.rule)
    if (field === '' || rule === '') continue
    out.push({ field, rule, message: text(entry.message) })
  }
  return out
}

function statusLine(res: Response): string {
  return res.statusText ? `${res.status} ${res.statusText}` : `${res.status}`
}

/** The last path segment of a type URI; undefined for about:blank or a type that is not a URI with a path. */
function slugOf(type: string): string | undefined {
  if (type === ABOUT_BLANK) return undefined
  let pathname: string
  try {
    pathname = new URL(type).pathname
  } catch {
    return undefined
  }
  const segments = pathname.split('/').filter((segment) => segment !== '')
  return segments.at(-1)
}

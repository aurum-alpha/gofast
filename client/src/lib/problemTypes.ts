/**
 * The problem types fastgen answers: the codes this client can branch on.
 *
 * This file mirrors two sources by hand, and problemTypes.test.ts reads both
 * to prove the mirror: the base in internal/server/problems.go, and the
 * service's own types in problem-type-declaration.json at the repository
 * root. A type added to the declaration is added here in the same change.
 *
 * A code is never renamed and never changes meaning. A type this client does
 * not list is handled by its status (see api.ts).
 */

/** What every type of this product starts with: the base, a slash, a slug. */
export const PROBLEM_TYPE_BASE = 'https://errors.aurumalpha.com/gofast'

/** The type of an answer whose status is the whole story. */
export const ABOUT_BLANK = 'about:blank'

/** The types pinned for every product, and so not in the declaration. */
export const PINNED_PROBLEM_SLUGS = [
  'internal-error',
  'invalid-request',
  'malformed-body',
] as const

/** fastgen's own types, as problem-type-declaration.json declares them. */
export const DECLARED_PROBLEM_SLUGS = [
  'channel-absent',
  'config-read-only',
  'cross-origin-request',
  'mail-not-sent',
  'refresh-in-progress',
  'resource-not-found',
  'stale-revision',
] as const

export type ProblemSlug =
  | (typeof PINNED_PROBLEM_SLUGS)[number]
  | (typeof DECLARED_PROBLEM_SLUGS)[number]

/** The full type a slug names. */
export function problemType(slug: ProblemSlug): string {
  return `${PROBLEM_TYPE_BASE}/${slug}`
}

import { describe, expect, it } from 'vitest'
import declarationSource from '../../../problem-type-declaration.json?raw'
import serverSource from '../../../internal/server/problems.go?raw'
import {
  DECLARED_PROBLEM_SLUGS,
  PINNED_PROBLEM_SLUGS,
  PROBLEM_TYPE_BASE,
  problemType,
} from './problemTypes'

type Declaration = {
  types: Record<string, { status: number; title: string; retired?: string }>
}

// problemTypes.ts is a hand mirror. These tests read what it mirrors, so a
// type added to the declaration, or a base moved in the server, fails here
// until the mirror follows.
describe('the problem types this client knows', () => {
  it('are the ones the declaration declares and has not retired', () => {
    const declaration = JSON.parse(declarationSource) as Declaration
    const live = Object.entries(declaration.types)
      .filter(([, entry]) => entry.retired === undefined)
      .map(([slug]) => slug)

    expect(live.length).toBeGreaterThan(0)
    expect([...DECLARED_PROBLEM_SLUGS].sort()).toEqual(live.sort())
  })

  it('do not repeat a pinned type as a declared one', () => {
    const pinned = new Set<string>(PINNED_PROBLEM_SLUGS)
    expect(DECLARED_PROBLEM_SLUGS.filter((slug) => pinned.has(slug))).toEqual(
      [],
    )
  })

  it('start with the base the server answers with', () => {
    const match = /const ProblemTypeBase = "([^"]+)"/.exec(serverSource)

    expect(match).not.toBeNull()
    expect(PROBLEM_TYPE_BASE).toBe(match?.[1])
    expect(problemType('stale-revision')).toBe(
      `${match?.[1] ?? ''}/stale-revision`,
    )
  })
})

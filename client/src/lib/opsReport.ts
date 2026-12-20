/** Ops report schedule + archive API helpers. */

import { apiFetch, apiJSON } from './api'

export type OpsReportSchedule = {
  enabled: boolean
  timezone: string
  send_at: string
  last_success_at?: string
  last_success_local?: string
  last_error?: string
  last_error_at?: string
  next_at?: string
  refresh_tallies?: Record<string, { successes: number; failures: number }>
}

export type OpsReportArchiveMeta = {
  id: string
  kind: string
  generated_at: string
  subject: string
  filename: string
}

export async function fetchOpsSchedule(): Promise<OpsReportSchedule> {
  return apiJSON<OpsReportSchedule>('/api/ops-report/schedule')
}

export async function fetchOpsArchives(): Promise<OpsReportArchiveMeta[]> {
  const body = await apiJSON<{ archives?: OpsReportArchiveMeta[] }>(
    '/api/ops-report/archives',
  )
  return body.archives ?? []
}

export async function testOpsSMTP(): Promise<void> {
  await apiFetch('/api/ops-report/test-smtp', { method: 'POST' })
}

export async function sendOpsPreview(): Promise<OpsReportArchiveMeta> {
  return apiJSON<OpsReportArchiveMeta>('/api/ops-report/send-preview', {
    method: 'POST',
  })
}

export async function resendOpsArchive(id: string): Promise<void> {
  await apiFetch(`/api/ops-report/archives/${encodeURIComponent(id)}/resend`, {
    method: 'POST',
  })
}

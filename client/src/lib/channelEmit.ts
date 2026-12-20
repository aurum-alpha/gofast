import { apiJSON, jsonBody } from './api'
import { reloadSummary, type ReloadResult } from './config'
import type { Channel, ChannelEmit } from './channel'

export type ChannelEmitResponse = {
  revision: string
  writable: boolean
  channel: Channel
  reloads?: ReloadResult[]
}

export async function fetchChannelEmit(
  provider: string,
  normalizedId: string,
): Promise<ChannelEmitResponse> {
  const path = `/api/channels/${encodeURIComponent(provider)}/${encodeURIComponent(normalizedId)}/emit`
  return apiJSON<ChannelEmitResponse>(path)
}

export async function saveChannelEmit(
  provider: string,
  normalizedId: string,
  revision: string,
  emit: ChannelEmit | null,
): Promise<ChannelEmitResponse> {
  const path = `/api/channels/${encodeURIComponent(provider)}/${encodeURIComponent(normalizedId)}/emit`
  return apiJSON<ChannelEmitResponse>(path, jsonBody('PUT', { revision, emit }))
}

export { reloadSummary }

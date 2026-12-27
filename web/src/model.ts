export type FileInfo = {
  path: string
  size: number
  bitrate: number | null
  duration: number | null
  sample_rate: number | null
  bit_depth: number | null
}
export type QueuedSource = {
  queued_job?: string
  queued_job_status?: string
  queued_file_status?: string
}
export type Result = FileInfo & QueuedSource & {
  id: string
  peer: string
  name: string
  folder: string
  format: string
  free_slot: boolean | null
  speed: number | null
  queue: number | null
}
export type Search = { id: string; query: string; peer?: string; count: number; status: string; partial_reason?: string }
export type Page = { items: Result[]; next_cursor?: string; total: number; revision: number; search: Search }
export type Filters = {
  extensions?: string[]
  text?: string
  min_size?: number
  max_size?: number
  min_bitrate?: number
  min_sample_rate?: number
  min_speed?: number
  max_queue?: number
  free_slots?: boolean
  peer?: string
}
export type LocalSource = { kind: 'download' | 'share'; job_id?: string; file_id?: string; path?: string; modified_at?: string }
export type LocalMatch = { source: LocalSource; file: Result }
export type SourceAttempt = {
  peer: string; path?: string; size?: number; downloaded_bytes: number; status: string
  attempts: number; error?: string; local?: boolean
}
export type JobFile = Result & {
  downloaded_bytes: number; bytes_per_second: number; status: string; attempts: number; error?: string
  source_id?: string; local_source?: LocalSource; previous_sources?: SourceAttempt[]
}
export type Job = {
  lidarr?: boolean
  id: string; title: string; peer: string; destination_profile: string; status: string; updated_at: string; created_at: string;
  error?: string; next_retry_at?: string; queue_position?: number; directory: string; files: JobFile[]; archived?: boolean; priority_file?: string
}
export type TransferGroup = 'all' | 'active' | 'queued' | 'completed' | 'needs_attention' | 'history' | 'outgoing'
export type Upload = {
  id: string; peer: string; path: string; size: number; uploaded_bytes: number; bytes_per_second: number;
  status: string; created_at: string; updated_at: string; queue_position?: number
}
export type Status = {
  capabilities: string[];
  session: { state: string; username?: string; port?: number; uploads: number; distributed: boolean; last_success_at?: string; last_share_search_at?: string };
  version: string; destinations: string[]; uptime_seconds: number; heap_bytes: number;
  transfers: { active: number; queued: number; needs_attention: number; bytes_per_second: number }
  transfer_window?: TransferWindow
}
export type TransferWindow = { allowed: boolean; scheduled: boolean; time_zone: string }
export type TrafficSettings = {
  limits: { max_downloads: number; max_per_peer: number; upload_slots: number; max_connections: number; max_upload_kib: number; max_download_kib: number };
  schedule: { enabled: boolean; time_zone: string; hours: number[] };
}
export type ShareView = {
  scanning: boolean; uploads: number;
  roots: { name: string; status: string; file_count: number; checked_at?: string; error?: string }[];
  preview: FileInfo[]
}
export type ShareFolder = { name: string; path: string }
export type StorageSettings = {
  download_folder: string; incomplete_folder: string; download_env?: string;
  share_folders: ShareFolder[]; shares_env?: string
}
export type SoulseekSettings = { username: string; password_saved: boolean; state: string; port?: number }
export type Conversation = { peer: string; unread: number }
export type ChatMessage = { id: number; text: string; sent_at: string; outgoing: boolean; unread: boolean }
export type Check = { name: string; status: string; message: string; action?: string; free_bytes?: number; checked_at?: string; last_success_at?: string }
export type Snapshot = { checks: Check[]; recent_issues: { transfer_id: string; message: string }[] }
export type Preset = { id: string; name: string; query: string; sort: string; view: View; filters: Filters }
export type Browse = { id: string; peer: string; status: 'running' | 'completed' | 'partial' | 'failed'; files: Result[]; error?: string; created_at: string }
export type BrowseTarget = { peer: string; folder?: string }
export type DirListing = { path?: string; parent?: string; entries: { name: string; path: string }[] }
export type PlayerTrack = { job: string; file: string; title: string; peer: string; format: string }
export type View = 'tracks' | 'albums' | 'files'
export const audioFormats = ['flac', 'mp3', 'wav', 'aac', 'm4a', 'ogg', 'opus', 'ape', 'alac'] as const
export function playableFormat(format: string) {
  return ['flac', 'mp3', 'wav', 'aac', 'm4a', 'ogg', 'opus'].includes(format.toLowerCase())
}
export function transferFileURL(job: string, file: string) {
  return '/api/v1/transfers/' + encodeURIComponent(job) + '/files/' + encodeURIComponent(file) + '/content'
}
export type Access = { required: boolean; username: string }
export type Key = { id: string; name: string; scope: string; key?: string }
export let csrf = ''
export function setCSRF(value: string) { csrf = value }
export class RequestError extends Error {
  constructor(message: string, public status: number) { super(message) }
}
export async function api<T>(url: string, method = 'GET', body?: unknown, headers: Record<string, string> = {}): Promise<T> {
  const res = await fetch('/api/v1' + url, {
    method,
    headers: { ...(body === undefined ? {} : { 'Content-Type': 'application/json' }), ...(csrf ? { 'X-CSRF-Token': csrf } : {}), ...headers },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!res.ok) {
    const err = await res.json().catch(() => ({}))
    throw new RequestError(err.message || 'The request failed.', res.status)
  }
  return res.status === 204 ? undefined as T : res.json()
}
export function createTransferQueue() {
  let fingerprint = ''
  let key = ''
  return (source: { search_id: string } | { browse_id: string }, files: Result[], destination: string) => {
    const request = { ...source, result_ids: files.map(file => file.id), destination_profile: destination }
    const next = JSON.stringify(request)
    if (next !== fingerprint) {
      fingerprint = next
      key = crypto.randomUUID?.() || Date.now() + '-' + Math.random()
    }
    return api<Job>('/transfers', 'POST', request, { 'Idempotency-Key': key })
  }
}
export function bytes(n: number): string {
  if (n < 1024) return n + ' B'
  const units = ['KiB', 'MiB', 'GiB', 'TiB']
  let i = 0
  n /= 1024
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++ }
  return n.toLocaleString(undefined, { maximumFractionDigits: n < 10 ? 1 : 0 }) + ' ' + units[i]
}
export const title = (s: string) => s.replaceAll('_', ' ').replace(/^./, c => c.toUpperCase())
export const states: Record<string, string> = {
  negotiating: 'Connecting to peer', remote_queued: 'Waiting on peer', file_connecting: 'Opening file connection', transferring: 'Downloading', verifying: 'Finalizing',
  retry_wait: 'Waiting to retry', ignored: 'Excluded', failed: 'Failed', completed: 'Complete', paused: 'Paused', queued: 'Queued', canceled: 'Canceled',
}
export function total(j: Job) { return j.files.reduce((n, f) => f.status === 'ignored' ? n : n + f.size, 0) }
export function done(j: Job) { return j.files.reduce((n, f) => f.status === 'ignored' ? n : n + f.downloaded_bytes, 0) }
export function jobGroup(j: Job): TransferGroup {
  if (['negotiating', 'file_connecting', 'transferring', 'verifying'].includes(j.status)) return 'active'
  if (j.status === 'remote_queued' && j.files.some(f => f.status === 'completed')) return 'active'
  if (j.status === 'failed') return 'needs_attention'
  if (j.status === 'canceled' || (j.status === 'completed' && j.archived)) return 'history'
  if (j.status === 'completed') return 'completed'
  return 'queued'
}
export function jobDisplayStatus(j: Job) { return jobGroup(j) === 'active' ? 'transferring' : j.status }
export function jobStatusLabel(j: Job) { return jobGroup(j) === 'active' ? states.transferring : states[j.status] || title(j.status) }
export function jobAction(j: Job): [string, string] | undefined {
  if (['negotiating', 'file_connecting', 'transferring', 'remote_queued', 'queued', 'retry_wait'].includes(j.status)) return ['pause', 'Pause']
  if (j.status === 'paused') return ['resume', 'Resume']
  if (j.status === 'failed') return ['retry', 'Retry']
}
export function fileAction(jobStatus?: string, fileStatus?: string) {
  if (!jobStatus || !fileStatus || fileStatus === 'completed' || fileStatus === 'ignored' || !['queued', 'paused', 'failed', 'retry_wait'].includes(jobStatus)) return
  if (fileStatus === 'failed' || fileStatus === 'retry_wait') return 'Retry file'
  return 'Download next'
}
export function retryFile(job: string, file: string) {
  return api<Job>('/transfers/' + encodeURIComponent(job) + '/files/' + encodeURIComponent(file) + '/retry', 'POST')
}
export function fileSourcePath(job: string, file: string) {
  return '/transfers/' + encodeURIComponent(job) + '/files/' + encodeURIComponent(file)
}
export function availability(r: Result) {
  return r.free_slot ? 'Free slot' : r.queue !== null ? 'Queue reported · ' + r.queue : 'Unknown'
}
export function quality(r: Result) {
  if (r.sample_rate != null) return [r.bit_depth ? r.bit_depth + ' bit' : '', r.sample_rate / 1000 + ' kHz'].filter(Boolean).join(' / ')
  return r.bitrate != null ? r.bitrate + ' kbps' : '—'
}
type Group = { id: string; name: string; sub: string; rows: Result[] }
export function groups(rows: Result[], view: View): Group[] {
  const out = new Map<string, Group>()
  for (const f of rows) {
    const parts = f.folder.split('/').filter(Boolean)
    const folder = parts.at(-1) || f.folder
    const artist = parts.length > 2 ? parts.at(-2) || '' : ''
    const track = f.name.replace(/\.[^.]+$/, '').replace(/^\d{1,3}[ ._-]+/, '')
    const name = view === 'albums' ? folder || f.name : view === 'tracks' ? track : f.name
    const context = view === 'albums' ? artist : [artist, folder].filter(Boolean).join(' · ')
    const normalized = (v: string) => v.normalize('NFKC').toLowerCase().replace(/\s+/g, ' ').trim()
    const identity = view === 'albums' && artist ? [normalized(name), normalized(context)].join('\t') : f.id
    const existing = out.get(identity)
    if (existing) existing.rows.push(f)
    else out.set(identity, { id: identity, name, sub: context, rows: [f] })
  }
  return [...out.values()]
}

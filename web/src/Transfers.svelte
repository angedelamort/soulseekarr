<script lang="ts">
  import { untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import { api, bytes, title, states, total, done, jobGroup, jobAction, playableFormat } from './model'
  import type { Job, JobFile, PlayerTrack } from './model'
  let { selectedJob, revision, showError, notify, find, onPlay }: {
    selectedJob: string; revision: number; showError: (e: unknown) => void; notify: (text: string) => void; find: (query: string) => void;
    open: (job: Job) => void; onPlay: (track: PlayerTrack) => void
  } = $props()
  function play(j: Job, f: JobFile) {
    if (f.status !== 'completed' || !playableFormat(f.format)) return
    onPlay({ job: j.id, file: f.id, title: f.name, peer: j.peer, format: f.format })
  }
  function playable(j: Job) {
    return j.files.filter(f => f.status === 'completed' && playableFormat(f.format))
  }
  const tabs = ['Active', 'Queued', 'Completed', 'Needs attention', 'History']
  let tab = $state('Active')
  let jobs = $state<Job[]>([])
  let next = $state('')
  let focused = $derived(jobs.find(j => j.id === selectedJob))
  let lastSelected = ''
  let lidarr = $state(false)
  let importID = $state<number>()
  let importStatus = $state('')
  let importing = $state(false)

  $effect(() => { const id = selectedJob; const change = revision; void change; untrack(() => void load('', id)) })
  $effect(() => {
    if (focused && focused.id !== lastSelected) {
      lastSelected = focused.id
      untrack(() => { tab = jobGroup(focused!); importID = undefined; importStatus = '' })
    }
    if (!selectedJob) lastSelected = ''
  })
  $effect(() => {
    if (selectedJob) untrack(async () => {
      lidarr = (await api<{key_saved: boolean; url: string}>('/integrations/lidarr').catch(() => undefined))?.key_saved || false
      const prior = await api<{id?: number; status?: string}>('/transfers/' + selectedJob + '/lidarr').catch(() => undefined)
      if (prior?.id) { importID = prior.id; importStatus = prior.status || 'queued' }
    })
  })
  async function load(cursor = '', id = selectedJob) {
    try {
      const data = await api<{items: Job[]; next_cursor?: string}>('/transfers?limit=100' + (cursor ? '&cursor=' + cursor : ''))
      next = data.next_cursor || ''
      const merged = cursor ? [...jobs, ...data.items.filter(j => !jobs.some(old => old.id === j.id))] : data.items
      if (id && !merged.some(j => j.id === id)) merged.push(await api<Job>('/transfers/' + id))
      jobs = merged
    } catch (e) { showError(e) }
  }
  async function action(j: Job, which: string) {
    if (which === 'discard-partials' && !window.confirm('Discard the incomplete files for this canceled transfer?')) return
    try {
      const updated = await api<Job>('/transfers/' + j.id + '/' + which, 'POST')
      jobs = jobs.map(j => j.id === updated.id ? updated : j)
      tab = jobGroup(updated)
      notify(states[updated.status] || updated.status)
    } catch (e) { showError(e) }
  }
  async function sendImport(j: Job, refresh = false) {
    importing = true
    try {
      const r = await api<{id?: number; status?: string}>('/transfers/' + j.id + '/lidarr' + (refresh ? '?refresh=1' : ''), refresh ? 'GET' : 'POST')
      importID = r.id; importStatus = r.status || 'queued'
    } catch (e) { showError(e) }
    finally { importing = false }
  }
</script>

<div class="toolbar transfer-tabs"><div class="segments" aria-label="Transfer state">
  {#each tabs as item}<button class:current={item === tab} aria-pressed={item === tab} onclick={() => tab = item}>{item}{#if jobs.filter(j => jobGroup(j) === item).length}<span class="tab-count">{jobs.filter(j => jobGroup(j) === item).length}</span>{/if}</button>{/each}
</div></div>
<div class="transfer-layout" class:with-detail={Boolean(focused)}>
  <section class="panel transfer-list">
    <div class="result-head">Name</div>
    {#each jobs.filter(j => jobGroup(j) === tab) as j (j.id)}
      {@const a = jobAction(j)}
      {@const ready = playable(j)}
      <div class="job-row" class:selected-row={j.id === selectedJob}>
        <a href={'#transfers/' + j.id} class="name-cell"><strong>{j.title}</strong><span>{j.peer} · {j.files.length} {j.files.length === 1 ? 'file' : 'files'}</span></a>
        <div class="job-state"><span>{states[j.status] || title(j.status)}</span><progress value={done(j)} max={total(j) || 1} aria-label={'Progress for ' + j.title}></progress><small>{bytes(done(j))} of {bytes(total(j))}</small></div>
        {#if ready.length === 1}<button type="button" class="icon-button" aria-label={'Play ' + ready[0].name} title={'Play ' + ready[0].name} onclick={() => play(j, ready[0])}><Icon name="play" size={16} /></button>{/if}
        {#if a}<button onclick={() => action(j, a[0])}>{a[1]}</button>{/if}
      </div>
    {:else}
      <div class="empty"><span class="empty-icon"><Icon name="Transfers" size={24} /></span><h2>No {tab === 'Needs attention' ? 'transfers need attention' : tab === 'History' ? 'canceled transfers' : tab.toLowerCase() + ' transfers'}</h2>{#if tab === 'Active'}<a href="#search" class="button">Find files</a>{/if}{#if tab === 'History'}<p class="muted">Completed downloads stay under Completed. History keeps canceled jobs.</p>{/if}</div>
    {/each}
    {#if next}<div class="more"><button onclick={() => load(next)}>Load more transfers</button></div>{/if}
  </section>
  {#if focused}
    {@const j = focused}
    {@const a = jobAction(j)}
    <section class="panel detail" aria-label="Transfer details">
      <div class="row spread"><h2>{j.title}</h2><a class="icon-button" aria-label="Close transfer details" href="#transfers"><Icon name="close" /></a></div>
      <p class="muted">{j.peer} · {title(j.destination_profile)}</p>
      <p>{j.files.filter(f => f.status === 'completed').length} of {j.files.length} files complete</p>
      {#if j.error}<p class="alert">{j.error}</p>{/if}
      {#if j.queue_position != null}<p class="muted">Peer queue position · {j.queue_position}</p>{/if}
      {#if j.next_retry_at}<p class="muted">Next retry {new Date(j.next_retry_at).toLocaleTimeString()}</p>{/if}
      {#if j.status === 'completed'}
        <p class="path">{j.directory}</p>
        {#if lidarr}
          <div class="row wrap">
            {#if importID}<span class="muted">Lidarr command · {title(importStatus)}</span><button disabled={importing} onclick={() => sendImport(j, true)}>Refresh</button>
            {:else}<button disabled={importing} onclick={() => sendImport(j)}>Import with Lidarr</button>{/if}
          </div>
        {/if}
      {/if}
      <ul class="file-list">
        {#each j.files as f (f.id)}
          <li>
            <Icon name="file" size={17} />
            <div>
              <strong>{f.name}</strong>
              <small>{states[f.status] || f.status}{f.attempts > 1 ? ' · ' + f.attempts + ' attempts' : ''}</small>
              {#if f.bytes_per_second}<small>{bytes(f.bytes_per_second)}/s{f.downloaded_bytes < f.size ? ' · ~' + Math.ceil((f.size - f.downloaded_bytes) / f.bytes_per_second) + 's' : ''}</small>{/if}
              {#if f.status === 'failed'}<button class="text-button" onclick={() => find(f.name.replace(/\.[^.]+$/, '').replace(/^\d+[ ._-]+/, ''))}>Find this file</button>{/if}
            </div>
            {#if f.status === 'completed' && playableFormat(f.format)}
              <button type="button" class="icon-button" aria-label={'Play ' + f.name} title={'Play ' + f.name} onclick={() => play(j, f)}><Icon name="play" size={16} /></button>
            {/if}
          </li>
        {/each}
      </ul>
      <div class="row wrap">
        {#if a}<button onclick={() => action(j, a[0])}>{a[1]}</button>{/if}
        {#if !['completed', 'canceled', 'verifying'].includes(j.status)}<button onclick={() => action(j, 'cancel')} title="Incomplete files are kept">Cancel download</button>{/if}
        {#if j.status === 'canceled' && j.files.some(f => f.status !== 'completed' && f.downloaded_bytes > 0)}<button onclick={() => action(j, 'discard-partials')}>Discard partial files</button>{/if}
      </div>
    </section>
  {/if}
</div>

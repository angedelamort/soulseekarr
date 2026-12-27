<script lang="ts">
  import { untrack } from 'svelte'
  import ContextMenu from './ContextMenu.svelte'
  import Icon from './Icon.svelte'
  import MatchSource from './MatchSource.svelte'
  import { api, bytes, title, states, total, done, jobGroup, jobAction, jobDisplayStatus, jobStatusLabel, playableFormat, fileAction } from './model'
  import type { BrowseTarget, Job, JobFile, SourceAttempt, PlayerTrack, TransferGroup, Upload } from './model'

  let { selectedJob, revision, online, showError, notify, find, select, onPlay, onBrowse }: {
    selectedJob: string; revision: number; online: boolean; showError: (e: unknown) => void; notify: (text: string) => void; find: (query: string) => void;
    select: (id: string) => void; onPlay: (track: PlayerTrack) => void; onBrowse: (target: BrowseTarget) => void
  } = $props()

  const groups: { id: TransferGroup; label: string }[] = [
    { id: 'all', label: 'All' }, { id: 'active', label: 'Active' }, { id: 'queued', label: 'Queued' },
    { id: 'completed', label: 'Completed' }, { id: 'needs_attention', label: 'Needs attention' },
  ]
  const detailTabs = ['General', 'Content'] as const
  const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
  type Page = { items: Job[]; next_cursor?: string; counts: Record<TransferGroup, number> }
  type UploadPage = { items: Upload[]; counts: Record<TransferGroup, number> }
  type TransferRow = {
    id: string; name: string; peer: string; size: number; transferred: number; speed: number; status: string;
    label: string; files: string; date: string; job?: Job
  }
  let tab = $state<TransferGroup>('all')
  let detailTab = $state<(typeof detailTabs)[number]>('General')
  let fileFilter = $state('all')
  let collapsedTracks = $state<string[]>([])

  function toggleTrack(id: string) {
    collapsedTracks = collapsedTracks.includes(id) ? collapsedTracks.filter(track => track !== id) : [...collapsedTracks, id]
  }

  function priorSources(job: Job, file: JobFile): SourceAttempt[] {
    // v0.1.15 retained the original peer on the job but discarded its attempt details.
    return file.previous_sources?.length ? file.previous_sources : [
      { peer: job.peer, status: 'unknown', downloaded_bytes: 0, attempts: 0 },
    ]
  }

  function sourceName(path: string | undefined, fallback: string) {
    return path?.split(/[\\/]/).pop() || fallback
  }

  let jobs = $state<Job[]>([])
  let uploads = $state<Upload[]>([])
  let counts = $state<Record<TransferGroup, number>>({ all: 0, active: 0, queued: 0, completed: 0, needs_attention: 0, history: 0, outgoing: 0 })
  let next = $state('')
  let pages = $state(1)
  let layout: HTMLDivElement
  let detailSize = $state(42)
  let loading = $state(true)
  let clearing = $state(false)
  let pending = $state<string[]>([])
  let matching = $state<{ job: string; file: string; release?: boolean }>()
  let matchingJob = $derived(jobs.find(j => j.id === matching?.job))
  let matchingFile = $derived(matchingJob?.files.find(f => f.id === matching?.file))
  let focused = $derived(jobs.find(j => j.id === selectedJob))
  let matchedTracks = $derived(focused?.files.filter(f => f.source_id) ?? [])
  let focusedUpload = $derived(uploads.find(u => u.id === selectedJob))
  let visible = $derived.by((): TransferRow[] => tab === 'outgoing'
    ? uploads.map(u => ({ id: u.id, name: uploadName(u), peer: u.peer, size: u.size, transferred: u.uploaded_bytes, speed: u.bytes_per_second,
        status: u.status, label: uploadStatus(u), files: `${u.uploaded_bytes === u.size && u.status === 'verifying' ? 1 : 0}/1`, date: u.created_at }))
    : jobs.filter(j => matches(j, tab)).map(j => ({ id: j.id, name: j.title, peer: peerLabel(j), size: total(j), transferred: done(j), speed: rate(j),
        status: jobDisplayStatus(j), label: jobStatusLabel(j), files: `${completedFiles(j)}/${j.files.length - ignoredFiles(j)}`, date: tab === 'history' ? j.updated_at : j.created_at, job: j })))
  let request = 0
  let applied = 0

  function matches(j: Job, group: TransferGroup) {
    const actual = jobGroup(j)
    return group === 'all' ? actual !== 'history' : actual === group
  }
  function play(j: Job, f: JobFile) {
    if (f.status !== 'completed' || !playableFormat(f.format)) return
    onPlay({ job: j.id, file: f.id, title: f.name, peer: f.peer || j.peer, format: f.format })
  }
  function peersFor(j: Job) { return [...new Set(j.files.filter(f => !f.local_source).map(f => f.peer || j.peer))] }
  function peerLabel(j: Job) {
    const peers = peersFor(j)
    const local = j.files.some(f => f.local_source)
    if (!peers.length) return local ? 'Local files' : j.peer
    if (peers.length === 1 && !local) return peers[0]
    return peers.length + (peers.length === 1 ? ' peer' : ' peers') + (local ? ' + local' : '')
  }
  function currentFile(j: Job) {
    return j.files.find(f => ['negotiating', 'remote_queued', 'file_connecting', 'transferring', 'verifying'].includes(f.status)) || j.files.find(f => f.id === j.priority_file) || j.files.find(f => f.status !== 'completed' && f.status !== 'ignored') || j.files[0]
  }
  function remoteFolders(j: Job) {
    return [...new Map(j.files.filter(f => !f.local_source).map(f => [f.peer + '\0' + f.folder, {peer: f.peer || j.peer, folder: f.folder}])).values()]
  }
  function playable(j: Job) {
    return j.files.filter(f => f.status === 'completed' && playableFormat(f.format))
  }
  function canCancel(j: Job) {
    return !['completed', 'canceled', 'verifying'].includes(j.status)
  }
  function ignoredFiles(j: Job) { return j.files.filter(f => f.status === 'ignored').length }
  function completedFiles(j: Job) { return j.files.filter(f => f.status === 'completed').length }
  function rate(j: Job) { return j.files.reduce((sum, f) => sum + f.bytes_per_second, 0) }
  function percent(downloaded: number, size: number, completed: boolean) {
    return completed ? 100 : size > 0 ? Math.min(100, Math.max(0, downloaded / size * 100)) : 0
  }
  function eta(remaining: number, speed: number) {
    if (remaining <= 0 || speed <= 0) return '—'
    const seconds = Math.ceil(remaining / speed)
    if (seconds < 60) return seconds + 's'
    const minutes = Math.ceil(seconds / 60)
    if (minutes < 60) return minutes + 'm'
    return Math.floor(minutes / 60) + 'h ' + (minutes % 60) + 'm'
  }
  function uploadName(u: Upload) { return u.path.split(/[\\/]/).at(-1) || u.path }
  function uploadStatus(u: Upload) {
    if (u.status === 'transferring') return 'Uploading'
    if (u.status === 'verifying') return 'Finishing'
    return states[u.status] || title(u.status)
  }
  function statusIcon(status: string) {
    if (status === 'completed') return 'check'
    if (status === 'failed') return 'alert'
    if (status === 'paused') return 'pause'
    if (status === 'canceled') return 'close'
    if (status === 'transferring') return 'Transfers'
    if (status === 'negotiating' || status === 'file_connecting' || status === 'verifying') return 'refresh'
    return 'clock'
  }
  function peerStatus(j: Job) {
    if (j.status === 'transferring' && currentFile(j)?.local_source) return 'Copying local file'
    if (j.status === 'transferring') return 'Transferring'
    if (j.status === 'negotiating') return 'Connecting'
    if (j.status === 'file_connecting') return 'Peer accepted the request'
    if (j.status === 'remote_queued') return j.queue_position ? 'Waiting in peer queue' : 'Awaiting peer response'
    return 'Unknown'
  }
  function chooseTab(group: TransferGroup) {
    if (group === tab) return
    if (selectedJob && !(focused && matches(focused, group)) && !(focusedUpload && group === 'outgoing')) select('')
    tab = group
    pages = 1
  }
  function resizeDetail(event: PointerEvent) {
    const handle = event.currentTarget as HTMLDivElement
    if (!handle.hasPointerCapture(event.pointerId)) return
    const bounds = layout.getBoundingClientRect()
    detailSize = Math.round(Math.max(25, Math.min(75, (bounds.bottom - event.clientY) / bounds.height * 100)))
  }
  function resizeDetailWithKey(event: KeyboardEvent) {
    if (!['ArrowUp', 'ArrowDown'].includes(event.key)) return
    event.preventDefault()
    detailSize = Math.max(25, Math.min(75, detailSize + (event.key === 'ArrowUp' ? 5 : -5)))
  }
  $effect(() => {
    const id = selectedJob; const change = revision; const group = tab; const pageCount = pages
    void change
    untrack(() => void load(group, id, pageCount))
  })
  $effect(() => {
    // Keep the chosen detail tab during live updates to the same job.
    void selectedJob
    detailTab = 'General'
    fileFilter = 'all'
    collapsedTracks = []
  })
  $effect(() => {
    if (tab !== 'outgoing') return
    const timer = setInterval(() => { if (!loading) void load() }, 1500)
    return () => clearInterval(timer)
  })

  async function load(group = tab, id = selectedJob, pageCount = pages) {
    const current = ++request
    loading = true
    try {
      if (id.startsWith('upload-') && group !== 'outgoing') { tab = 'outgoing'; pages = 1; return }
      if (id && !id.startsWith('upload-') && group === 'outgoing') { tab = 'all'; pages = 1; return }
      if (group === 'outgoing') {
        const data = await api<UploadPage>('/transfers/uploads')
        if (current < applied || id !== selectedJob || group !== tab) return
        applied = current
        uploads = data.items
        counts = data.counts
        jobs = []
        next = ''
        if (id && !uploads.some(u => u.id === id)) select('')
        return
      }
      let merged: Job[] = []
      let cursor = ''
      let newCounts = counts
      for (let i = 0; i < pageCount; i++) {
        const data = await api<Page>('/transfers?limit=100&group=' + group + (cursor ? '&cursor=' + encodeURIComponent(cursor) : ''))
        if (current < applied || id !== selectedJob || group !== tab) return
        newCounts = data.counts
        merged = [...merged, ...data.items.filter(j => !merged.some(old => old.id === j.id))]
        cursor = data.next_cursor || ''
        if (!cursor) break
      }
      if (id && !merged.some(j => j.id === id)) {
        const job = await api<Job>('/transfers/' + encodeURIComponent(id))
        if (current < applied || id !== selectedJob || group !== tab) return
        merged.push(job)
        if (!matches(job, group)) {
          tab = jobGroup(job) === 'history' ? 'history' : group === 'history' ? 'all' : jobGroup(job)
          pages = 1
        }
      }
      applied = current
      counts = newCounts
      next = cursor
      jobs = merged
      uploads = []
    } catch (e) { if (current === request) showError(e) }
    finally { if (current === request) loading = false }
  }

  let menu: ContextMenu
  let menuID = $state('')
  let menuRow = $derived(visible.find(row => row.id === menuID))

  async function action(j: Job, which: string, file?: JobFile) {
    if (pending.includes(j.id)) return
    if (which === 'discard-partials' && !window.confirm('Discard the incomplete files for this canceled transfer?')) return
    pending = [...pending, j.id]
    const group = tab
    try {
      const path = file ? '/files/' + encodeURIComponent(file.id) + '/' + which : '/' + which
      const body = which === 'do-not-download' ? { do_not_download: file?.status !== 'ignored' } : undefined
      const updated = await api<Job>('/transfers/' + encodeURIComponent(j.id) + path, 'POST', body)
      applied = ++request
      jobs = jobs.map(job => job.id === updated.id ? updated : job)
      if (j.id === selectedJob || (tab === group && tab !== 'all' && !selectedJob)) {
        if (!matches(updated, tab)) { tab = jobGroup(updated); pages = 1 }
      }
      if (which === 'send-to-lidarr') notify('Available to Lidarr on its next refresh')
      else if (body) notify(body.do_not_download ? 'File excluded' : 'File added back')
      else notify(file ? 'Selected file queued next' : states[updated.status] || updated.status)
      void load()
    } catch (e) { showError(e) }
    finally { pending = pending.filter(id => id !== j.id) }
  }
  function attached(updated: Job, count?: number) {
    applied = ++request
    const changed = updated.files.filter(f => f.source_id !== focused?.files.find(old => old.id === f.id)?.source_id)
    jobs = jobs.map(j => j.id === updated.id ? updated : j)
    if (!matches(updated, tab)) { tab = jobGroup(updated); pages = 1 }
    collapsedTracks = collapsedTracks.filter(id => !changed.some(f => f.id === id))
    matching = undefined
    notify(count && count > 1 ? count + ' tracks matched to another release' : 'Replacement attached to the album')
    void load()
  }
  async function clearCompleted() {
    clearing = true
    try {
      const result = await api<{cleared: number}>('/transfers/clear-completed', 'POST')
      applied = ++request
      if (focused?.status === 'completed' && !focused.archived) select('')
      jobs = jobs.map(j => j.status === 'completed' ? { ...j, archived: true } : j)
      notify(result.cleared + (result.cleared === 1 ? ' completed transfer moved to History' : ' completed transfers moved to History'))
      void load()
    } catch (e) { showError(e) }
    finally { clearing = false }
  }
</script>

{#snippet progressBar(transferred: number, size: number, status: string, label: string)}
  {@const pct = percent(transferred, size, status === 'completed')}
  <div class="transfer-progress" class:complete={status === 'completed'}>
    <progress value={status === 'completed' ? size || 1 : transferred} max={size || 1} aria-label={label}></progress>
    <span>{pct.toFixed(1)}%</span>
  </div>
{/snippet}

{#snippet statusBadge(status: string, label: string, outgoing = false)}
  <span class="transfer-status" data-status={status} title={label}><Icon name={outgoing && status === 'transferring' ? 'upload' : statusIcon(status)} size={15} /><span>{label}</span></span>
{/snippet}

<div class="transfer-page">
  <ContextMenu bind:this={menu}>
    {#if menuRow}
      {@const row = menuRow}
      <button onclick={() => select(row.id)}>View details</button>
      {#if row.job}
        {@const job = row.job}
        {@const next = jobAction(job)}
        {#if job.status === 'completed' && !job.lidarr}
          <button disabled={pending.includes(job.id)} onclick={() => action(job, 'send-to-lidarr')}>Send to Lidarr</button>
        {/if}
        {#if next}
          <button disabled={pending.includes(job.id)} onclick={() => action(job, next[0])}>{next[1]}</button>
        {/if}
      {/if}
      <button onclick={() => find(row.name)}>Search for name</button>
    {/if}
  </ContextMenu>
  <div class="toolbar transfer-tabs">
    <div class="transfer-filters">
      <div class="segments" aria-label="Transfer state">
        {#each groups as item}<button class:current={item.id === tab} aria-pressed={item.id === tab} onclick={() => chooseTab(item.id)}>{item.label}{#if counts[item.id]}<span class="tab-count">{counts[item.id]}</span>{/if}</button>{/each}
      </div>
      <button class="history-toggle" class:current={tab === 'outgoing'} aria-pressed={tab === 'outgoing'} onclick={() => chooseTab('outgoing')}><Icon name="upload" size={16} />Outgoing{#if counts.outgoing}<span class="tab-count">{counts.outgoing}</span>{/if}</button>
      <button class="history-toggle" class:current={tab === 'history'} aria-pressed={tab === 'history'} onclick={() => chooseTab('history')}><Icon name="clock" size={16} />History{#if counts.history}<span class="tab-count">{counts.history}</span>{/if}</button>
    </div>
    {#if tab !== 'history' && tab !== 'outgoing'}
      <button class="clear-completed" disabled={!counts.completed || clearing} title="Move completed transfers to History" onclick={clearCompleted}><Icon name="check" size={16} />Clear completed</button>
    {/if}
  </div>
  <div class="transfer-layout" class:with-detail={Boolean(focused || focusedUpload)} bind:this={layout} style:--transfer-detail-size={detailSize + '%'}>
    <section class="panel transfer-list" aria-label={tab === 'history' ? 'Transfer history' : tab === 'outgoing' ? 'Outgoing transfers' : 'Transfer list'}>
      <div class="transfer-table-scroll">
        <table class="transfer-table" aria-label={tab === 'history' ? 'Transfer history' : tab === 'outgoing' ? 'Outgoing transfers' : 'Transfers'}>
          <thead><tr><th scope="col" class="transfer-name">Name</th><th scope="col" class="transfer-size">Size</th><th scope="col" class="transfer-progress-col">Progress</th><th scope="col" class="transfer-state-col">Status</th><th scope="col" class="transfer-peer">Peer</th><th scope="col" class="transfer-files">Files</th><th scope="col" class="transfer-rate">{tab === 'outgoing' ? 'Up speed' : 'Down speed'}</th><th scope="col" class="transfer-eta">ETA</th><th scope="col" class="transfer-date">{tab === 'history' ? 'Updated' : 'Added'}</th>{#if tab !== 'outgoing'}<th scope="col" class="transfer-actions-col">Actions</th>{/if}</tr></thead>
          <tbody>
            {#each visible as row (row.id)}
              <!-- The name link provides keyboard access to the same selection as clicking the row. -->
              <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
              <tr class="job-row" class:selected-row={row.id === selectedJob} oncontextmenu={event => {
                if (!event.defaultPrevented) return
                menuID = row.id
                void menu.open(event)
              }} onclick={event => { if (!(event.target instanceof Element) || !event.target.closest('button, a')) select(row.id) }}>
                <td class="transfer-name"><a href={'#transfers/' + row.id} class="name-cell" title={row.name} aria-current={row.id === selectedJob ? 'true' : undefined}><strong>{row.name}</strong><span class="transfer-mobile-meta">{row.peer} · {bytes(row.size)} · {row.files} files{row.speed ? ' · ' + bytes(row.speed) + '/s' : ''}</span></a></td>
                <td class="transfer-size numeric">{bytes(row.size)}</td>
                <td class="transfer-progress-col">{@render progressBar(row.transferred, row.size, row.status, 'Progress for ' + row.name)}</td>
                <td class="transfer-state-col">{@render statusBadge(row.status, row.label, !row.job)}</td>
                <td class="transfer-peer" title={row.peer}>{row.peer}</td>
                <td class="transfer-files numeric">{row.files}</td>
                <td class="transfer-rate numeric">{row.speed ? bytes(row.speed) + '/s' : '—'}</td>
                <td class="transfer-eta numeric">{eta(row.size - row.transferred, row.speed)}</td>
                <td class="transfer-date" title={date.format(new Date(row.date))}>{date.format(new Date(row.date))}</td>
                {#if row.job}
                  {@const j = row.job}
                  {@const a = jobAction(j)}
                  {@const ready = playable(j)}
                  <td class="transfer-actions-col">
                  <div class="job-actions">
                    {#if j.status === 'completed'}
                      {#if j.lidarr}
                        <span class="muted">Sent to Lidarr</span>
                      {:else}
                        <button disabled={pending.includes(j.id)} onclick={() => action(j, 'send-to-lidarr')}>Send to Lidarr</button>
                      {/if}
                    {/if}
                    {#if ready.length === 1}<button type="button" class="icon-button" aria-label={'Play ' + ready[0].name} title={'Play ' + ready[0].name} onclick={() => play(j, ready[0])}><Icon name="play" size={15} /></button>{/if}
                    {#if a}<button disabled={pending.includes(j.id)} onclick={() => action(j, a[0])}>{a[1]}</button>{/if}
                    {#if j.status === 'retry_wait'}<button disabled={pending.includes(j.id)} onclick={() => action(j, 'retry')}>Retry</button>{/if}
                    {#if canCancel(j)}<button disabled={pending.includes(j.id)} onclick={() => action(j, 'cancel')} title="Incomplete files are kept">Cancel</button>{/if}
                  </div>
                  </td>
                {/if}
              </tr>
            {/each}
          </tbody>
        </table>
        {#if !visible.length}
          <div class="empty transfer-empty"><span class="empty-icon"><Icon name="Transfers" size={24} /></span>
            {#if loading}<p class="muted">Loading transfers…</p>
            {:else if tab === 'history'}<h2>No transfer history</h2><p class="muted">Cleared completed and canceled transfers appear here.</p>
            {:else if tab === 'outgoing'}<h2>No outgoing transfers</h2><p class="muted">Files requested by other Soulseek users appear here.</p>
            {:else}<h2>{tab === 'all' ? 'No transfers' : tab === 'needs_attention' ? 'No transfers need attention' : 'No ' + tab + ' transfers'}</h2>{#if tab === 'all'}<a class="button" href="#search">Find files</a>{/if}{/if}
          </div>
        {/if}
        {#if next}<div class="more"><button disabled={loading} onclick={() => pages++}>Load more transfers</button></div>{/if}
      </div>
      <div class="transfer-list-foot"><span>{visible.length} of {counts[tab]} transfers</span><span>{tab === 'history' ? 'History' : tab === 'outgoing' ? 'Uploads' : 'Downloads'}</span></div>
    </section>

    {#if focused || focusedUpload}
      {@const heading = focused?.title || (focusedUpload ? uploadName(focusedUpload) : '')}
      <!-- Focusable separator supports resizing with the arrow keys as well as dragging. -->
      <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
      <div class="transfer-resize" role="separator" title="Drag to resize" aria-label="Resize transfer details" aria-controls="transfer-details" aria-orientation="horizontal" aria-valuemin={25} aria-valuemax={75} aria-valuenow={detailSize} tabindex="0"
        onpointerdown={event => { event.preventDefault(); event.currentTarget.setPointerCapture(event.pointerId) }} onpointermove={resizeDetail} onkeydown={resizeDetailWithKey}></div>
      <section id="transfer-details" class="panel transfer-detail" aria-label="Transfer details">
        <div class="transfer-detail-bar">
          <div class="transfer-detail-tabs" role="group" aria-label="Transfer detail tabs">
            {#each detailTabs as item}<button class:current={detailTab === item} aria-pressed={detailTab === item} onclick={() => detailTab = item}><Icon name={item === 'General' ? 'info' : 'Shares'} size={16} />{item}</button>{/each}
          </div>
          <strong class="transfer-detail-title" title={heading}>{heading}</strong>
          <a class="icon-button" aria-label="Close transfer details" href="#transfers"><Icon name="close" size={17} /></a>
        </div>
        {#if focused}
        {@const j = focused}
        {@const fileCount = completedFiles(j)}
        {@const ignored = ignoredFiles(j)}
        {@const speed = rate(j)}
        {@const sourceFile = currentFile(j)}
        {#if detailTab === 'General'}
          <div class="transfer-general transfer-detail-body">
            {#if j.error}<p class="alert transfer-error">{j.error}</p>{/if}
            <div class="transfer-detail-progress">
              <div class="row spread wrap">{@render statusBadge(jobDisplayStatus(j), jobStatusLabel(j))}<span class="numeric">{bytes(done(j))} of {bytes(total(j))} · <span>{fileCount} of {j.files.length} files complete</span></span></div>
              {@render progressBar(done(j), total(j), j.status, 'Overall transfer progress')}
            </div>
            <div class="transfer-facts">
              <div><h3>Transfer</h3><dl>
                <dt>Size</dt><dd>{bytes(total(j))}</dd>
                <dt>Remaining</dt><dd>{bytes(Math.max(0, total(j) - done(j)))}</dd>
                <dt>Download speed</dt><dd>{bytes(speed)}/s</dd>
                <dt>ETA</dt><dd>{eta(total(j) - done(j), speed)}</dd>
                <dt>Added</dt><dd>{date.format(new Date(j.created_at))}</dd>
                <dt>Last updated</dt><dd>{date.format(new Date(j.updated_at))}</dd>
              </dl></div>
              <div><h3>Peer</h3><dl>
                <dt>Username</dt><dd>{#each peersFor(j) as peer}<div><button type="button" class="text-button" title={'Browse ' + peer} onclick={() => onBrowse({ peer, folder: '' })}>{peer}</button></div>{:else}Local files{/each}{#if j.files.some(f => f.local_source) && peersFor(j).length}<small>Local files also assigned</small>{/if}</dd>
                <dt>Peer status</dt><dd>{peerStatus(j)}</dd>
                <dt>Queue position</dt><dd>{j.queue_position ?? '—'}</dd>
                {#if sourceFile?.speed != null}<dt>Reported speed</dt><dd>{bytes(sourceFile.speed)}/s</dd>{/if}
                {#if sourceFile?.free_slot != null}<dt>Reported slot</dt><dd>{sourceFile.free_slot ? 'Available' : 'Busy'}</dd>{/if}
                {#if j.next_retry_at}<dt>Next retry</dt><dd>{date.format(new Date(j.next_retry_at))}</dd>{/if}
              </dl></div>
              <div><h3>Files &amp; destination</h3><dl>
                <dt>Type</dt><dd>{j.files.length === 1 ? 'File' : 'Folder'}</dd>
                <dt>Files complete</dt><dd>{fileCount} / {j.files.length}</dd>
                <dt>Destination</dt><dd>{title(j.destination_profile)}</dd>
                <dt>Remote {j.files.length === 1 ? 'file' : 'folder'}</dt>
                <dd>
                  {#if j.files.length === 1 && !j.files[0].local_source}
                    <button type="button" class="text-button" title="Browse containing folder" onclick={() => onBrowse({ peer: j.files[0].peer || j.peer, folder: j.files[0].folder })}>{j.files[0].path}</button>
                  {:else}
                    {#each remoteFolders(j) as source (source.peer + '\0' + source.folder)}
                      <div><button type="button" class="text-button" title={'Browse ' + source.peer + ' folder'} onclick={() => onBrowse(source)}>{source.folder || 'Shared folders'}</button></div>
                    {:else}—{/each}
                  {/if}
                </dd>
                <dt>Download folder</dt><dd>{j.directory || '—'}</dd>
              </dl></div>
            </div>
            {#if j.status === 'canceled' && j.files.some(f => f.status !== 'completed' && f.downloaded_bytes > 0)}<button class="align-start" disabled={pending.includes(j.id)} onclick={() => action(j, 'discard-partials')}>Discard partial files</button>{/if}
          </div>
        {:else}
          <div class="transfer-content transfer-detail-body">
            <div class="transfer-content-toolbar row spread wrap">
              <span>{fileCount} of {j.files.length} files complete · {#if ignored}{ignored} excluded &middot; {/if}{j.files.length - fileCount - ignored} remaining</span>
              {#if j.files.length > 1 && !['completed', 'canceled', 'verifying'].includes(j.status)}
                {@const missing = j.files.find(f => f.status !== 'completed' && f.status !== 'ignored')}
                {#if missing}
                  <button class="release-action" disabled={!online} onclick={() => matching = { job: j.id, file: missing.id, release: true }}>
                    <Icon name="Search" size={15} />Match another release
                  </button>
                {/if}
              {/if}
              {#if matchedTracks.length}
                {@const anyOpen = matchedTracks.some(track => !collapsedTracks.includes(track.id))}
                <button class="text-button" onclick={() => collapsedTracks = anyOpen ? matchedTracks.map(track => track.id) : []}>{anyOpen ? 'Collapse sources' : 'Expand sources'}</button>
              {/if}
              <select aria-label="Filter transfer files" bind:value={fileFilter}><option value="all">All files</option><option value="incomplete">Missing / incomplete</option><option value="completed">Downloaded</option></select>
            </div>
            <div class="transfer-content-scroll">
              <table class="transfer-content-table" aria-label="Transfer content">
                <thead><tr><th scope="col" class="content-name">Name</th><th scope="col" class="content-size">Size</th><th scope="col" class="content-progress">Progress</th><th scope="col" class="content-priority">Download priority</th><th scope="col" class="content-state">Status</th><th scope="col" class="content-rate">Down speed</th><th scope="col" class="content-actions">Actions</th></tr></thead>
                <tbody>
                  {#each j.files.filter(f => fileFilter === 'all' || (fileFilter === 'completed' ? f.status === 'completed' : f.status !== 'completed' && f.status !== 'ignored')) as f (f.id)}
                    {@const nextAction = fileAction(j.status, f.status)}
                    <tr class="content-file" class:downloaded={f.status === 'completed'}>
                      <td class="content-name">
                        {#if f.source_id}
                          <button class="content-file-name track-toggle" aria-expanded={!collapsedTracks.includes(f.id)} onclick={() => toggleTrack(f.id)}>
                            <span aria-hidden="true">{collapsedTracks.includes(f.id) ? '+' : '−'}</span>
                            <strong title={f.name}>{f.name}</strong>
                            <small>{(f.previous_sources?.length || 1) + 1} sources</small>
                          </button>
                          {#if collapsedTracks.includes(f.id)}<small class="replacement-source" title={f.path}>Source · {f.peer}</small>{/if}
                        {:else}
                          <span class="content-file-name" title={f.path}><Icon name={f.status === 'completed' ? 'check' : 'file'} size={15} /><strong>{f.name}</strong></span>
                        {/if}
                        {#if f.error && (!f.source_id || collapsedTracks.includes(f.id))}<small class="file-error">{f.error}</small>{/if}
                      </td>
                      <td class="content-size numeric">{bytes(f.size)}</td>
                      <td class="content-progress">{@render progressBar(f.downloaded_bytes, f.size, f.status, 'Progress for ' + f.name)}</td>
                      <td class="content-priority">
                        {#if !j.archived && j.status !== 'canceled' && !['completed', 'verifying'].includes(f.status)}
                          {@const lastFile = fileCount === 0 && j.files.length - ignored === 1 && f.status !== 'ignored'}
                          <select aria-label={'Download priority for ' + f.name} disabled={pending.includes(j.id)}
                            onchange={event => {
                              event.currentTarget.value = f.status === 'ignored' ? 'skip' : 'normal'
                              void action(j, 'do-not-download', f)
                            }}>
                            <option value="normal" selected={f.status !== 'ignored'}>Normal</option>
                            <option value="skip" selected={f.status === 'ignored'} disabled={lastFile}>Do not download</option>
                          </select>
                        {:else}
                          {f.status === 'ignored' ? 'Do not download' : 'Normal'}
                        {/if}
                      </td>
                      <td class="content-state">{@render statusBadge(f.status, states[f.status] || title(f.status))}{#if j.priority_file === f.id && f.status === 'queued'}<small>Next file</small>{/if}{#if f.attempts > 1}<small>{f.attempts} attempts</small>{/if}</td>
                      <td class="content-rate numeric">{f.bytes_per_second ? bytes(f.bytes_per_second) + '/s' : '—'}</td>
                      <td class="content-actions"><div class="job-actions">
                        {#if nextAction}<button type="button" class="icon-button" disabled={pending.includes(j.id)} aria-label={nextAction + ' ' + f.name} title={nextAction + ' ' + f.name} onclick={() => action(j, 'retry', f)}><Icon name={nextAction === 'Retry file' ? 'refresh' : 'Transfers'} size={15} /></button>{/if}
                        {#if f.status !== 'completed' && f.status !== 'ignored' && j.status !== 'canceled' && j.status !== 'completed'}<button class="text-button" aria-label={'Match another version of ' + f.name} onclick={() => matching = { job: j.id, file: f.id }}>Match another version</button>{/if}
                        {#if f.status === 'failed'}<button class="icon-button" aria-label="Find this file" title="Search normally" onclick={() => find(f.name.replace(/\.[^.]+$/, '').replace(/^\d+[ ._-]+/, ''))}><Icon name="Search" size={15} /></button>{/if}
                        {#if f.status === 'completed' && playableFormat(f.format)}<button type="button" class="icon-button" aria-label={'Play ' + f.name} title={'Play ' + f.name} onclick={() => play(j, f)}><Icon name="play" size={15} /></button>{/if}
                      </div></td>
                    </tr>
                    {#if f.source_id && !collapsedTracks.includes(f.id)}
                      <tr class="content-file source-row current-source">
                        <td class="content-name">
                          <div class="source-identity" title={f.peer + ' · ' + f.path}>
                            <strong>{sourceName(f.path, f.name)}</strong>
                            <span>Source · {f.peer}</span>
                          </div>
                          {#if f.error}<small class="file-error">{f.error}</small>{/if}
                        </td>
                        <td class="content-size numeric">{bytes(f.size)}</td>
                        <td class="content-progress">{@render progressBar(f.downloaded_bytes, f.size, f.status, 'Source progress for ' + f.peer + ' · ' + f.name)}</td>
                        <td class="content-priority"></td>
                        <td class="content-state">
                          {@render statusBadge(f.status, f.local_source && f.status === 'transferring' ? 'Copying' : states[f.status] || title(f.status))}
                          {#if f.status === 'remote_queued' && j.status === 'remote_queued' && j.queue_position}<small>Position {j.queue_position}</small>{/if}
                        </td>
                        <td class="content-rate numeric">{f.bytes_per_second ? bytes(f.bytes_per_second) + '/s' : '—'}</td>
                        <td class="content-actions">Current · {f.attempts} {f.attempts === 1 ? 'attempt' : 'attempts'}</td>
                      </tr>
                      {#each priorSources(j, f) as source, index}
                        <tr class="content-file source-row previous-source">
                          <td class="content-name">
                            <div class="source-identity" title={source.path ? source.peer + ' · ' + source.path : source.peer}>
                              <strong>{sourceName(source.path, f.name)}</strong>
                              <span>{source.local ? 'Local' : 'Peer'} · {source.peer}</span>
                            </div>
                            {#if source.error}<small class="file-error">{source.error}</small>{/if}
                          </td>
                          <td class="content-size numeric">{source.size ? bytes(source.size) : '—'}</td>
                          <td class="content-progress">{#if source.size}{@render progressBar(source.downloaded_bytes, source.size, source.status, 'Last progress for ' + source.peer + ' · ' + f.name)}{:else}—{/if}</td>
                          <td class="content-priority"></td>
                          <td class="content-state">
                            {#if source.status === 'failed'}{@render statusBadge('failed', 'Failed')}
                            {:else if source.status === 'unknown'}History unavailable
                            {:else}Replaced<small>Last state · {states[source.status] || title(source.status)}</small>{/if}
                          </td>
                          <td class="content-rate numeric">—</td>
                          <td class="content-actions">{index === 0 ? 'Original' : 'Previous'}{#if source.attempts} · {source.attempts} {source.attempts === 1 ? 'attempt' : 'attempts'}{/if}</td>
                        </tr>
                      {/each}
                    {/if}
                  {:else}<tr><td colspan="6" class="content-empty muted">No {fileFilter === 'completed' ? 'downloaded' : 'incomplete'} files</td></tr>{/each}
                </tbody>
              </table>
            </div>
          </div>
        {/if}
        {:else if focusedUpload}
          {@const u = focusedUpload}
          {#if detailTab === 'General'}
            <div class="transfer-general transfer-detail-body">
              <div class="transfer-detail-progress">
                <div class="row spread wrap">{@render statusBadge(u.status, uploadStatus(u), true)}<span class="numeric">{bytes(u.uploaded_bytes)} of {bytes(u.size)} uploaded</span></div>
                {@render progressBar(u.uploaded_bytes, u.size, u.status, 'Overall upload progress')}
              </div>
              <div class="transfer-facts">
                <div><h3>Transfer</h3><dl>
                  <dt>Size</dt><dd>{bytes(u.size)}</dd>
                  <dt>Remaining</dt><dd>{bytes(Math.max(0, u.size - u.uploaded_bytes))}</dd>
                  <dt>Upload speed</dt><dd>{bytes(u.bytes_per_second)}/s</dd>
                  <dt>ETA</dt><dd>{eta(u.size - u.uploaded_bytes, u.bytes_per_second)}</dd>
                  <dt>Added</dt><dd>{date.format(new Date(u.created_at))}</dd>
                </dl></div>
                <div><h3>Peer</h3><dl>
                  <dt>Username</dt><dd><button type="button" class="text-button" title={'Browse ' + u.peer} onclick={() => onBrowse({ peer: u.peer, folder: '' })}>{u.peer}</button></dd>
                  <dt>Peer status</dt><dd>{u.status === 'transferring' ? 'Receiving file' : u.status === 'negotiating' ? 'Connecting' : 'Unknown'}</dd>
                  <dt>Queue position</dt><dd>{u.queue_position ?? '—'}</dd>
                </dl></div>
                <div><h3>Shared file</h3><dl>
                  <dt>Name</dt><dd>{uploadName(u)}</dd>
                  <dt>Path</dt><dd>{u.path}</dd>
                </dl></div>
              </div>
            </div>
          {:else}
            <div class="transfer-content transfer-detail-body">
              <div class="transfer-content-toolbar">1 file · {bytes(u.uploaded_bytes)} of {bytes(u.size)} uploaded</div>
              <div class="transfer-content-scroll">
                <table class="transfer-content-table" aria-label="Transfer content">
                  <thead><tr><th scope="col" class="content-name">Name</th><th scope="col" class="content-size">Size</th><th scope="col" class="content-progress">Progress</th><th scope="col" class="content-state">Status</th><th scope="col" class="content-rate">Up speed</th></tr></thead>
                  <tbody><tr class="content-file">
                    <td class="content-name"><span class="content-file-name" title={u.path}><Icon name="file" size={15} /><strong>{uploadName(u)}</strong></span></td>
                    <td class="content-size numeric">{bytes(u.size)}</td>
                    <td class="content-progress">{@render progressBar(u.uploaded_bytes, u.size, u.status, 'Progress for ' + uploadName(u))}</td>
                    <td class="content-state">{@render statusBadge(u.status, uploadStatus(u), true)}</td>
                    <td class="content-rate numeric">{u.bytes_per_second ? bytes(u.bytes_per_second) + '/s' : '—'}</td>
                  </tr></tbody>
                </table>
              </div>
            </div>
          {/if}
        {/if}
      </section>
    {/if}
  </div>
</div>
{#if matching && matchingJob && matchingFile}
  {#key matching.job + ':' + matching.file}<MatchSource release={matching.release} job={matchingJob} file={matchingFile} {online} onClose={() => matching = undefined} onAttached={attached} />{/key}
{/if}

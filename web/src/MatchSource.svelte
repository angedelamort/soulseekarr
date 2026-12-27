<script lang="ts">
  import { onDestroy, untrack } from 'svelte'
  import ReleaseTracks from './ReleaseTracks.svelte'
  import Icon from './Icon.svelte'
  import { api, bytes, availability, quality, fileSourcePath, RequestError } from './model'
  import type { Job, JobFile, Result, LocalMatch, LocalSource, Filters, Search, Page } from './model'

  let { release = false, job, file, online, onClose, onAttached }: {
    release?: boolean; job: Job; file: JobFile; online: boolean; onClose: () => void; onAttached: (job: Job, count?: number) => void
  } = $props()

  type Candidate = { file: Result; local?: LocalSource }
  const MiB = 1024 * 1024
  let tab = $state<'soulseek' | 'local'>(untrack(() => release || online ? 'soulseek' : 'local'))
  let query = $state(untrack(() => release ? job.title.replace(/\[(flac|mp3|wav|m4a|ogg|opus)\]$/i, '').replace(/[^\p{L}\p{N}]+/gu, ' ').trim() : searchQuery(job, file)))
  let minSize = $state<number | undefined>(untrack(() => Math.floor(file.size * 0.9 / MiB * 10) / 10))
  let maxSize = $state<number | undefined>(untrack(() => Math.ceil(file.size * 1.1 / MiB * 10) / 10))
  let minRate = $state<number | undefined>(untrack(() => file.sample_rate ?? undefined))
  let search = $state<Search>()
  let candidates = $state<Candidate[]>([])
  let selected = $state('')
  let choice = $derived(candidates.find(candidate => candidate.file.id === selected))
  let busy = $state(false)
  let attaching = $state(false)
  let searched = $state(false)
  let error = $state('')
  let nextCursor = $state('')
  let activeFilters: Filters = {}
  let request = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let alive = true
  let running = $derived(['negotiating', 'remote_queued', 'file_connecting', 'transferring'].includes(job.status))

  function searchQuery(job: Job, file: JobFile) {
    const stem = file.name.replace(/\.[^.]+$/, '')
    const parts = stem.split(/\s+[-–—]\s+/)
    const number = parts.findIndex(part => /^\d{1,4}$/.test(part))
    const folders = file.folder.split('/').filter(Boolean)
    const parent = folders.at(-2) || ''
    const artist = number >= 2 ? parts[0] : job.title.includes(' - ') ? job.title.split(' - ')[0] : /^(music|audio|downloads|shares|\d+)$/i.test(parent) ? '' : parent
    let track = number !== -1 && number < parts.length - 1 ? parts.slice(number + 1).join(' ') : stem.replace(/^\d{1,4}[ ._-]+/, '')
    if (artist && track.toLowerCase().startsWith(artist.toLowerCase() + ' - ')) track = track.slice(artist.length + 3)
    return [artist, track].filter(Boolean).join(' ').replace(/[^\p{L}\p{N}\s]/gu, ' ').replace(/\s+/g, ' ').trim()
  }
  function filters(): Filters {
    return { extensions: [file.format], min_size: minSize === undefined ? undefined : Math.floor(minSize * MiB),
      max_size: maxSize === undefined ? undefined : Math.ceil(maxSize * MiB), min_sample_rate: tab === 'soulseek' ? minRate : undefined }
  }
  function incompatibility(candidate: Result) {
    if (candidate.id === (file.source_id || file.id)) return 'Current source'
    if (candidate.format !== file.format) return 'Different format'
    if (candidate.sample_rate && file.sample_rate && candidate.sample_rate !== file.sample_rate) return 'Different sample rate'
    if (candidate.bit_depth && file.bit_depth && candidate.bit_depth !== file.bit_depth) return 'Different bit depth'
    if (candidate.duration && file.duration && Math.abs(candidate.duration - file.duration) > 3) return 'Different duration'
    if (candidate.queued_job && !(candidate.queued_job === job.id && candidate.id === file.id)) return 'Already assigned to a transfer'
    return ''
  }
  function stopActiveSearch() {
    clearTimeout(timer)
    if (search?.status === 'running') void api('/searches/' + search.id, 'DELETE').catch(() => {})
    search = undefined
  }
  function switchTab(next: typeof tab) {
    if (tab === next || attaching) return
    request++
    stopActiveSearch()
    tab = next
    selected = ''; candidates = []; nextCursor = ''; searched = false; busy = false; error = ''
  }
  async function runSearch() {
    if (busy || attaching || (tab === 'soulseek' && (!online || query.trim().length < 2))) return
    if ((minSize ?? 0) < 0 || (maxSize ?? 0) < 0 || (maxSize && minSize && maxSize < minSize)) { error = 'Enter a valid file size range.'; return }
    const id = ++request
    stopActiveSearch()
    selected = ''; candidates = []; nextCursor = ''; error = ''; searched = true; busy = true
    activeFilters = release ? { extensions: [...new Set(job.files.filter(f => f.status !== 'completed' && f.status !== 'ignored').map(f => f.format))] } : filters()
    try {
      if (tab === 'local') {
        const matches = await api<LocalMatch[]>(fileSourcePath(job.id, file.id) + '/local-matches', 'POST', { query: query.trim(), filters: activeFilters })
        if (id === request && alive) candidates = matches.map(match => ({ file: match.file, local: match.source }))
      } else {
        const next = await api<Search>('/searches', 'POST', { query: query.trim(), filters: activeFilters })
        if (id !== request || !alive) { if (next.status === 'running') void api('/searches/' + next.id, 'DELETE').catch(() => {}); return }
        search = next
        await loadResults(id, next.id)
      }
    } catch (e) { if (id === request && alive) error = e instanceof Error ? e.message : 'Could not search for the track.' }
    finally { if (id === request && alive) busy = false }
  }
  async function loadResults(id: number, searchID: string, cursor = '') {
    const params = new URLSearchParams({ sort: 'recommended', limit: release ? '250' : '120', filters: JSON.stringify(activeFilters) })
    if (cursor) params.set('cursor', cursor)
    try {
      const page = await api<Page>('/searches/' + searchID + '/results?' + params)
      if (id !== request || !alive) return
      search = page.search
      const results = page.items.map(file => ({ file }))
      candidates = cursor ? [...candidates, ...results.filter(candidate => !candidates.some(previous => previous.file.id === candidate.file.id))] : results
      nextCursor = page.next_cursor || ''
      if (page.search.status === 'running') timer = setTimeout(() => void loadResults(id, searchID), 1000)
    } catch (e) {
      if (id !== request || !alive) return
      if (e instanceof RequestError && e.status === 404) {
        search = undefined
        candidates = []
        nextCursor = ''
        error = 'These search results have expired. Search again to refresh them.'
      } else {
        error = e instanceof Error ? e.message : 'Could not load search results.'
      }
    }
  }
  async function attach(matches?: {file_id: string; result_id: string}[]) {
    const candidate = choice
    if (attaching || (!matches && (!candidate || incompatibility(candidate.file) || file.status === 'completed'))) return
    const endpoint = matches ? '/transfers/' + encodeURIComponent(job.id) + '/replace-release' : fileSourcePath(job.id, file.id) + '/replace-source'
    const source = matches ? { search_id: search?.id, matches } : candidate?.local ? { local_source: candidate.local } : { search_id: search?.id, result_id: candidate?.file.id }
    attaching = true; error = ''
    let paused = false
    try {
      if (running) {
        await api('/transfers/' + encodeURIComponent(job.id) + '/pause', 'POST')
        paused = true
      }
      for (let attempt = 0; ; attempt++) {
        try {
          const updated = await api<Job>(endpoint, 'POST', source)
          onAttached(updated, matches?.length)
          return
        } catch (e) {
          if (!paused || attempt >= 5 || !(e instanceof RequestError) || e.status !== 409 || !e.message.includes('pause the transfer')) throw e
          await new Promise(resolve => setTimeout(resolve, 250))
        }
      }
    } catch (e) {
      error = e instanceof RequestError && e.status === 404
        ? 'The transfer or selected source is no longer available. Refresh the transfer and search again.'
        : e instanceof Error ? e.message : 'Could not attach the file.'
      if (paused) error += ' The transfer was paused.'
    }
    finally { attaching = false }
  }
  function duration(seconds: number | null) { return seconds == null ? '—' : Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0') }
  function close() { if (!attaching) onClose() }
  onDestroy(() => { alive = false; request++; stopActiveSearch() })
</script>

<div class="browse-modal-backdrop" role="presentation" onclick={e => { if (e.target === e.currentTarget) close() }}>
  <div class="match-modal panel" role="dialog" aria-modal="true" aria-label={release ? "Match another release" : "Match another version"}>
    <header class="row spread">
      <h2>{release ? 'Match another release' : 'Match another version'}</h2>
      <button class="icon-button" disabled={attaching} aria-label="Close match dialog" onclick={close}><Icon name="close" size={18} /></button>
    </header>
    {#if release}
      <form class="row wrap" onsubmit={e => { e.preventDefault(); void runSearch() }}>
        <input style="flex: 1; min-width: 0" aria-label="Release title" bind:value={query} maxlength="300" />
        <button class="primary" disabled={busy || attaching || !online || query.trim().length < 2}>Search releases</button>
      </form>
    {:else}
    <div class="match-target"><strong>{file.name}</strong><span>{job.title}</span><small>{file.format.toUpperCase()} · {quality(file)} · {bytes(file.size)} · {duration(file.duration)}</small></div>
    <div class="row spread wrap">
      <div class="segments" aria-label="Replacement sources"><button class:current={tab === 'soulseek'} aria-pressed={tab === 'soulseek'} onclick={() => switchTab('soulseek')}>Soulseek</button><button class:current={tab === 'local'} aria-pressed={tab === 'local'} onclick={() => switchTab('local')}>Local files</button></div>
      <button class="text-button" onclick={() => { minSize = undefined; maxSize = undefined; minRate = undefined }}>Clear size and rate filters</button>
    </div>
    <form class="match-search-form" onsubmit={event => { event.preventDefault(); void runSearch() }}>
      <label class="match-query">Search titles<input aria-label="Find replacement file" bind:value={query} maxlength="300" placeholder="Artist and track title" /></label>
      <label>Format<input value={file.format.toUpperCase()} readonly /></label>
      <label>Min size (MiB)<input type="number" min="0" step="0.1" bind:value={minSize} /></label>
      <label>Max size (MiB)<input type="number" min="0" step="0.1" bind:value={maxSize} /></label>
      {#if tab === 'soulseek'}<label>Min sample rate (Hz)<input type="number" min="0" bind:value={minRate} /></label>{/if}
      <button class="primary" disabled={busy || attaching || (tab === 'soulseek' && (!online || query.trim().length < 2))}><Icon name="Search" size={16} />Search</button>
    </form>
    {/if}
    {#if error}<div class="alert" role="alert">{error}</div>{/if}
    {#if release}
      <ReleaseTracks {job} results={candidates.map(c => c.file)} {attaching} {running} {searched} searching={busy || search?.status === 'running'} {attach} {close} />
      {#if nextCursor && search && search.status !== 'running'}<button disabled={attaching} onclick={() => search && loadResults(request, search.id, nextCursor)}>Load more files</button>{/if}
    {:else}
    <div class="match-results" aria-label="Replacement candidates">
      {#if candidates.length}
        <div class="match-result-grid match-result-head"><span>File / source</span><span>Quality</span><span>Size</span><span>{tab === 'soulseek' ? 'Availability' : 'Location'}</span></div>
        {#each candidates as candidate (candidate.file.id)}
          {@const reason = incompatibility(candidate.file)}
          <button type="button" class="match-result-grid match-result" class:current={selected === candidate.file.id} aria-pressed={selected === candidate.file.id} disabled={Boolean(reason) || attaching} onclick={() => selected = candidate.file.id}>
            <div class="name-cell"><strong>{candidate.file.name}</strong><span>{candidate.file.peer} · {candidate.file.folder}</span>{#if reason}<small class="warning">{reason}</small>{/if}</div>
            <span>{quality(candidate.file)}<small>{duration(candidate.file.duration)}</small></span>
            <span>{bytes(candidate.file.size)}<small>{Math.round((candidate.file.size / (file.size || 1) - 1) * 100)}% difference</small></span>
            <span>{candidate.local ? (candidate.local.kind === 'download' ? 'Downloads' : 'Shared library') : availability(candidate.file)}{#if candidate.file.speed}<small>{bytes(candidate.file.speed)}/s</small>{/if}</span>
          </button>
        {/each}
        {#if nextCursor && search && search.status !== 'running'}<div class="more"><button onclick={() => search && loadResults(request, search.id, nextCursor)}>Load more files</button></div>{/if}
      {:else}<div class="empty match-empty"><Icon name={tab === 'local' ? 'Shares' : 'Search'} size={24} /><p>{busy || search?.status === 'running' ? 'Searching for matching files…' : searched ? 'No matches. Try widening the size range or shortening the search.' : tab === 'local' ? 'Search completed downloads and indexed shared music folders.' : 'Search for the artist and track, then choose the matching release.'}</p></div>{/if}
    </div>
    <footer class="row spread wrap">
      <span class="muted">{search?.status === 'running' ? 'Searching peers…' : candidates.length + ' matches'}{#if choice} · {choice.file.name} from {choice.file.peer}{/if}</span>
      <div class="row"><button disabled={attaching} onclick={close}>Cancel</button><button class="primary" disabled={!choice || Boolean(choice && incompatibility(choice.file)) || attaching || file.status === 'completed' || job.status === 'verifying' || job.status === 'canceled'} onclick={() => attach()}>{attaching ? 'Attaching…' : running ? 'Pause & attach' : 'Attach to album'}</button></div>
    </footer>
    {/if}
  </div>
</div>

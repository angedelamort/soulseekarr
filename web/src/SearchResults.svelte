<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import ContextMenu from './ContextMenu.svelte'
  import Icon from './Icon.svelte'
  import { api, bytes, title, groups, availability, quality, RequestError, createTransferQueue } from './model'
  import type { Status, Result, Search, Page, Filters, Preset, BrowseTarget, View } from './model'

  let { status, online, updates, prefill, onPrefill, notify, showError, onBrowse, destinations, destination = $bindable() }: {
    status?: Status; online: boolean; updates?: { type: string; data: unknown }; prefill: string;
    onPrefill: () => void; notify: (text: string, job?: string) => void; showError: (e: unknown) => void;
    onBrowse: (target: BrowseTarget) => void; destinations: string[]; destination: string
  } = $props()
  const views: View[] = ['tracks', 'albums', 'files']
  const formats = ['flac', 'mp3', 'wav', 'aac', 'm4a', 'ogg', 'opus', 'ape', 'alac']
  const albumFileOrder = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
  let query = $state('')
  let peer = $state('')
  let search = $state<Search>()
  let history = $state<Search[]>([])
  let page = $state<Page>()
  let rows = $state<Result[]>([])
  let filters = $state<Filters>({})
  let draft = $state<Filters>({})
  let sort = $state('recommended')
  let view = $state<View>('tracks')
  let filtersOpen = $state(false)
  let pending = $state(false)
  let busy = $state(false)
  let expanded = $state<string[]>([])
  let selection = $state<Result[]>([])
  let list: HTMLDivElement
  let rid = 0
  const enqueue = createTransferQueue()
  let presets = $state<Preset[]>([])
  let presetName = $state('')
  let presetOpen = $state(false)
  let displayRows = $derived(groups(rows, view))
  let hiddenCount = $derived(selection.filter(f => !rows.some(r => r.id === f.id)).length)
  let pendingCount = $derived(Math.max(0, (search?.count || 0) - (page?.revision || 0)))
  let runningID = $derived(search?.status === 'running' ? search.id : undefined)

  onMount(() => {
    const preferred = localStorage.getItem('soulseekarr.view') as View
    if (views.includes(preferred)) view = preferred
    void options()
  })
  $effect(() => {
    const update = updates
    if (update) untrack(() => applyUpdate(update))
  })
  $effect(() => {
    const id = runningID
    if (!id) return
    // Reconcile with the daemon even if the event stream is buffered or disconnected.
    let canceled = false
    let timer = setTimeout(checkSearch, 2000)
    async function checkSearch() {
      try {
        const next = await api<Search>('/searches/' + id)
        if (!canceled) refreshResults(next)
      } catch (e) {
        if (!canceled && runningID === id && search && e instanceof RequestError && e.status === 404) {
          search = { ...search, status: 'expired' }
        }
      } finally {
        if (!canceled && runningID === id) timer = setTimeout(checkSearch, 2000)
      }
    }
    return () => { canceled = true; clearTimeout(timer) }
  })
  $effect(() => {
    if (prefill) untrack(() => { query = prefill; peer = ''; onPrefill(); void start() })
  })
  async function options() {
    try { [presets, history] = await Promise.all([api<Preset[]>('/presets'), api<Search[]>('/searches')]) } catch (e) { showError(e) }
  }
  function applyUpdate(update: {type: string; data: unknown}) {
    if (!search) return
    if (update.type === 'reset') { void load(); return }
    refreshResults(update.data as Search)
  }
  function updateSearch(next: Search) {
    if (search?.id !== next.id || next.count < search.count || (search.status !== 'running' && next.status === 'running')) return false
    search = next
    return true
  }
  function refreshResults(next: Search) {
    if (!updateSearch(next) || next.count === page?.revision) return
    if (!selection.length && !expanded.length && (list?.scrollTop || 0) < 4 && !list?.contains(document.activeElement)) void load()
    else pending = true
  }
  async function start() {
    if (!query.trim() || busy) return
    busy = true
    const scoped = peer.trim()
    const nextFilters = { ...filters, peer: scoped || undefined }
    try { openSearch(await api('/searches', 'POST', { query, peer: scoped || undefined, filters: nextFilters })); filters = nextFilters; void options() }
    catch (e) { showError(e) }
    finally { busy = false }
  }
  function openSearch(next: Search) {
    search = next; query = next.query; peer = next.peer || ''; selection = []; expanded = []; rows = []; page = undefined; pending = false
    void load()
  }
  async function stop() {
    if (!search) return
    try { refreshResults(await api<Search>('/searches/' + search.id, 'DELETE')) }
    catch (e) { showError(e) }
  }
  async function load(cursor = '') {
    if (!search) return
    const id = ++rid
    const q = new URLSearchParams({ sort, filters: JSON.stringify(filters), limit: '120' })
    if (cursor) q.set('cursor', cursor)
    try {
      const data = await api<Page>('/searches/' + search.id + '/results?' + q)
      if (id !== rid || search.id !== data.search.id) return
      page = data
      rows = cursor ? [...rows, ...data.items].slice(-720) : data.items
      updateSearch(data.search)
      pending = search.count > data.revision
    } catch (e) { if (id === rid) showError(e) }
  }
  function setView(v: View) { view = v; expanded = []; localStorage.setItem('soulseekarr.view', v) }
  function toggle(key: string) { expanded = expanded.includes(key) ? expanded.filter(id => id !== key) : [...expanded, key] }
  const sourceCount = (n: number) => n === 1 ? '1 source' : n + ' sources'
  const trackCount = (n: number) => n === 1 ? '1 track' : n + ' tracks'
  const folderLeaf = (folder: string) => folder.split('/').filter(Boolean).at(-1) || folder
  type SourceGroup = { key: string; peer: string; folder: string; rows: Result[] }
  type RowModel = {
    name: string; subtitle: string; depth: number; select: Result[]; selectLabel?: string
    expand: boolean; open: boolean; ontoggle?: () => void; browsePeer?: string; browseFolder?: string
    download: Result[]; downloadLabel: string; format: string; qualityText: string; free: boolean
    speed: number | null; size: number; availabilityText: string; queuedJob?: string
  }
  function albumSources(files: Result[]): SourceGroup[] {
    const order: SourceGroup[] = []
    const index = new Map<string, SourceGroup>()
    for (const file of files) {
      const key = file.peer + '\0' + file.folder
      let source = index.get(key)
      if (!source) {
        source = { key, peer: file.peer, folder: file.folder, rows: [] }
        index.set(key, source)
        order.push(source)
      }
      source.rows.push(file)
    }
    for (const source of order) source.rows.sort((a, b) => albumFileOrder.compare(a.name, b.name))
    return order
  }
  function describeFiles(files: Result[]) {
    const first = files[0]
    const format = files.every(file => file.format === first.format) ? first.format : 'mix'
    const qualities = files.map(quality)
    const free = files.some(file => file.free_slot)
    const speed = files.reduce<number | null>((best, file) => file.speed != null && (best == null || file.speed > best) ? file.speed : best, null)
    const sample = files.find(file => file.free_slot) || first
    return {
      format, qualityText: qualities.every(item => item === qualities[0]) ? qualities[0] : '—', free, speed,
      size: files.reduce((total, file) => total + file.size, 0),
      availabilityText: free ? 'Free slot' : availability({ ...sample, free_slot: null }),
      queuedJob: files.every(file => file.queued_job && file.queued_job === first.queued_job) ? first.queued_job : undefined,
    }
  }
  function sameAlbum(album: string, folder: string) {
    const leaf = folderLeaf(folder).normalize('NFKC').toLowerCase().replace(/\s+/g, ' ').trim()
    return leaf === album.normalize('NFKC').toLowerCase().replace(/\s+/g, ' ').trim()
  }
  function fileRow(file: Result, name: string, subtitle: string, depth: number): RowModel {
    return {
      name, subtitle, depth, select: [file], expand: false, open: false, browsePeer: file.peer, browseFolder: file.folder,
      download: [file], downloadLabel: 'Queue ' + name, format: file.format, qualityText: quality(file), free: file.free_slot === true,
      speed: file.speed, size: file.size, availabilityText: availability(file), queuedJob: file.queued_job,
    }
  }
  function setIndeterminate(node: HTMLInputElement, value: boolean) {
    node.indeterminate = value
    return { update(next: boolean) { node.indeterminate = next } }
  }
  function pick(rows: Result[]) {
    const before = selection
    const ids = new Set(rows.map(r => r.id))
    const all = rows.every(r => before.some(old => old.id === r.id))
    const additions = rows.filter(r => !r.queued_job && !before.some(old => old.id === r.id))
    if (!all && before.length + additions.length > 100) { notify('Select up to 100 files per transfer.'); return }
    if (!all && before.length && additions.some(f => f.peer !== before[0].peer)) { notify('Choose files from one peer per transfer.'); return }
    selection = all ? before.filter(f => !ids.has(f.id)) : [...before, ...additions]
  }
  async function queue(files: Result[]) {
    if (!files.length || !search || busy || !destination) return
    if (files.length > 100) { notify('Select up to 100 files per transfer.'); return }
    const searchID = search.id
    busy = true
    try {
      const j = await enqueue({ search_id: searchID }, files, destination)
      notify(files.length + (files.length === 1 ? ' file queued' : ' files queued'), j.id)
      if (search?.id === searchID) {
        const ids = new Set(files.map(f => f.id))
        selection = selection.filter(f => !ids.has(f.id))
        rows = rows.map(f => ids.has(f.id) ? { ...f, queued_job: j.id } : f)
        void load()
      }
    } catch (e) { showError(e) }
    finally { busy = false }
  }
  function apply() { filters = $state.snapshot(draft); peer = filters.peer || ''; filtersOpen = false; void load() }
  function clear() { filters = {}; draft = {}; peer = ''; void load() }
  async function savePreset() {
    try {
      presets = [...presets, await api<Preset>('/presets', 'POST', { name: presetName, query, filters, sort, view })]
      presetName = ''; presetOpen = false; notify('Preset saved')
    } catch (e) { showError(e) }
  }
  function pickPreset(p: Preset) {
    query = p.query; sort = p.sort; setView(p.view); filters = p.filters; draft = { ...p.filters }; peer = p.filters.peer || ''; presetOpen = false; void start()
  }
  async function removePreset(p: Preset) {
    try { await api('/presets/' + p.id, 'DELETE'); presets = presets.filter(x => x.id !== p.id) }
    catch (e) { showError(e) }
  }
  let menu: ContextMenu
  let context = $state.raw<RowModel>()
</script>

<ContextMenu bind:this={menu}>
  {#if context}
    {@const item = context}
    {@const available = item.download.filter(file => !file.queued_job)}
    {#if available.length}
      <button disabled={busy || !destination} onclick={() => queue(available)}>Queue to {destination}</button>
    {/if}
    {#if item.select.some(file => !file.queued_job)}
      <button onclick={() => pick(item.select)}>Toggle selection</button>
    {/if}
    {#if item.browsePeer}
      <button onclick={() => onBrowse({ peer: item.browsePeer || '', folder: item.browseFolder })}>Browse {item.browsePeer}</button>
    {/if}
    <button onclick={() => { query = item.name; void start() }}>Search for name</button>
  {/if}
</ContextMenu>
<form class="searchbar" onsubmit={(e) => { e.preventDefault(); void start() }}>
  <label class="searchfield"><Icon name="Search" size={19} /><input aria-label="Search Soulseek" placeholder={status?.session.state === 'demo' ? 'Try Night Atlas or Meridian' : 'Artist, album, track, or filename'} bind:value={query} minlength="2" maxlength="300" required /></label>
  <label class="searchfield search-peer"><input aria-label="Search username" placeholder="Username" bind:value={peer} maxlength="64" /></label>
  <button class="primary" disabled={busy || !online}>Search</button>
  <button type="button" class:active={presetOpen} onclick={() => presetOpen = !presetOpen}>Presets</button>
</form>
{#if presetOpen}
  <section class="panel stack compact">
    {#each presets as p (p.id)}
      <div class="row spread"><button class="text-button" onclick={() => pickPreset(p)}>{p.name}</button><button aria-label={'Delete preset ' + p.name} class="icon-button" onclick={() => removePreset(p)}><Icon name="close" size={15} /></button></div>
    {:else}<p class="muted">No saved presets.</p>{/each}
    <form class="row" onsubmit={(e) => { e.preventDefault(); void savePreset() }}><input aria-label="Preset name" placeholder="Preset name" maxlength="64" bind:value={presetName} required /><button disabled={query.trim().length < 2}>Save preset</button></form>
  </section>
{/if}
<div class="toolbar">
  <div class="segments" aria-label="Result view">
    {#each views as v}<button class:current={v === view} aria-pressed={v === view} onclick={() => setView(v)}>{title(v)}</button>{/each}
  </div>
  <div class="row tools">
    <button class:active={filtersOpen || Object.keys(filters).length > 0 || !!peer} onclick={() => { draft = { ...$state.snapshot(filters), peer: peer || filters.peer }; filtersOpen = !filtersOpen }}><Icon name="Settings" size={16} /> Filters</button>
    <label class="sr-only" for="sort">Sort results</label>
    <select id="sort" bind:value={sort} onchange={() => load()} title="Recommended prioritizes free slots, shorter queues, and reported upload speed">
      <option value="recommended">Recommended</option><option value="fastest">Fastest</option><option value="queue">Shortest queue</option><option value="name">Name</option>
    </select>
  </div>
</div>
{#if filtersOpen}
  <form class="panel filter-form" onsubmit={(e) => { e.preventDefault(); apply() }}>
    <label>Format <select value={draft.extensions?.[0] || ''} onchange={(e) => draft.extensions = e.currentTarget.value ? [e.currentTarget.value] : undefined}><option value="">Any format</option>{#each formats as f}<option value={f}>{f.toUpperCase()}</option>{/each}</select></label>
    <label>Username <input bind:value={draft.peer} maxlength="64" placeholder="Any user" /></label>
    <label>File or peer <input bind:value={draft.text} type="search" /></label>
    <label>Minimum bitrate <input bind:value={draft.min_bitrate} type="number" min="0" placeholder="kbps" /></label>
    <label>Minimum sample rate <input bind:value={draft.min_sample_rate} type="number" min="0" placeholder="Hz" /></label>
    <label>Maximum queue <input bind:value={draft.max_queue} type="number" min="0" /></label>
    <label class="check-label"><input type="checkbox" bind:checked={draft.free_slots} /> Free slots only</label>
    <div class="row"><button type="button" onclick={clear}>Clear</button><button class="primary">Apply</button></div>
  </form>
{/if}
<div class="result-status row spread" aria-live="polite">
  {#if search}
    <div class="row wrap">
      <span>{(page?.total || 0).toLocaleString()} matching files{search.peer ? ' from ' + search.peer : ''}</span>
      {#if search.status === 'running'}
        <span class="status-live"><span class="dot online"></span> Searching</span><button class="text-button" onclick={stop}>Stop</button>
      {:else if search.status === 'stopped'}<span>Search stopped</span>
      {:else if search.status === 'expired'}<span>Search expired</span>
      {:else if search.status === 'finished' && !search.partial_reason}<span>Search complete</span>{/if}
      {#if search.partial_reason}<span class="warning">Partial results · {title(search.partial_reason)}</span>{/if}
    </div>
    {#if pending}<button onclick={() => load()}>Show {pendingCount || ''} new results</button>{/if}
  {:else}<span>Search results</span>{/if}
</div>

{#snippet row(model: RowModel)}
  {@const picked = model.select.filter(file => selection.some(item => item.id === file.id)).length}
  {@const checked = model.select.length > 0 && picked === model.select.length}
  {@const ready = model.download.filter(file => !file.queued_job)}
  <div class="result-grid result-row" class:source={model.depth > 0} class:track={model.depth > 1} class:selected-row={checked}
    role="group" oncontextmenu={event => {
      if (!event.defaultPrevented) return
      context = model
      void menu.open(event)
    }}>
    <span class="row select-cell">
      {#if model.expand}<button class="disclose" class:open={model.open} aria-label={'Expand ' + model.name} aria-expanded={model.open} onclick={() => model.ontoggle?.()}><Icon name="chevron" size={14} /></button>{:else}<span class="disclose spacer"></span>{/if}
      {#if model.select.length}<input type="checkbox" checked={checked} use:setIndeterminate={picked > 0 && !checked} disabled={model.select.every(file => file.queued_job)} aria-label={'Select ' + (model.selectLabel || model.name)} onclick={() => pick(model.select)} />{/if}
    </span>
    <div class="name-cell"><strong>{model.name}</strong><span>{model.subtitle}</span>{#if model.queuedJob}<a href={'#transfers/' + model.queuedJob}>Already queued</a>{/if}</div>
    <div class="format-cell"><span class="format">{(model.format || 'file').toUpperCase()}</span><small>{model.qualityText}</small></div>
    <div class="availability" class:positive={model.free}>{model.availabilityText}</div>
    <div class="numeric secondary">{model.speed == null ? '—' : bytes(model.speed) + '/s'}</div>
    <div class="numeric secondary">{bytes(model.size)}</div>
    <div class="result-actions">
      {#if model.browsePeer}<button class="icon-button" onclick={() => onBrowse({ peer: model.browsePeer || '', folder: model.browseFolder })} aria-label={'Browse ' + model.browsePeer} title={'Browse ' + model.browsePeer}><Icon name="Browse" size={16} /></button>{/if}
      {#if model.download.length}<button class="icon-button" disabled={busy || !destination || !ready.length} onclick={() => queue(ready)} aria-label={model.downloadLabel} title={model.downloadLabel}><Icon name="Transfers" size={16} /></button>{/if}
    </div>
  </div>
{/snippet}

<div class="results scroller" bind:this={list}>
  <div class="result-head result-grid"><span></span><span>Title / Folder</span><span>Format</span><span>Availability</span><span>Reported speed</span><span>Size</span><span></span></div>
  {#each displayRows as group (group.id)}
    {@const sources = albumSources(group.rows)}
    {#if sources.length > 1}
      {@const preferred = sources[0]}
      {@render row({
        ...describeFiles(preferred.rows), name: group.name, depth: 0, select: [], expand: true, open: expanded.includes(group.id), ontoggle: () => toggle(group.id),
        subtitle: sourceCount(sources.length) + (group.sub ? ' · ' + group.sub : ''), download: preferred.rows, downloadLabel: 'Queue ' + group.name + ' from ' + preferred.peer,
      })}
      {#if expanded.includes(group.id)}
        {#each sources as source (source.key)}
          {@const label = sources.filter(item => item.peer === source.peer).length > 1 ? source.peer + ' ' + folderLeaf(source.folder) : source.peer}
          {@const detail = sameAlbum(group.name, source.folder) ? '' : ' · ' + folderLeaf(source.folder)}
          {@render row({
            ...describeFiles(source.rows), name: source.peer, selectLabel: label, subtitle: trackCount(source.rows.length) + detail, depth: 1, select: source.rows,
            expand: false, open: false, browsePeer: source.peer, browseFolder: source.folder, download: source.rows, downloadLabel: 'Queue tracks from ' + label,
          })}
          {#each source.rows as file (file.id)}{@render row(fileRow(file, file.name, file.folder, 2))}{/each}
        {/each}
      {/if}
    {:else}
      {@const files = sources[0]?.rows || []}
      {@const first = files[0]}
      {#if first && files.length > 1}
        {@render row({
          ...describeFiles(files), name: group.name, depth: 0, select: files, expand: true, open: expanded.includes(group.id), ontoggle: () => toggle(group.id),
          subtitle: sourceCount(1) + (group.sub ? ' · ' + group.sub : ''), browsePeer: first.peer, browseFolder: first.folder, download: files, downloadLabel: 'Queue ' + group.name,
        })}
        {#if expanded.includes(group.id)}
          {#each files as file (file.id)}{@render row(fileRow(file, file.name, file.peer + (file.folder ? ' · ' + file.folder : ''), 1))}{/each}
        {/if}
      {:else if first}
        {@render row(fileRow(first, group.name, first.peer + (group.sub ? ' · ' + group.sub : ''), 0))}
      {/if}
    {/if}
  {:else}
    <div class="empty">
      <span class="empty-icon"><Icon name="Search" size={26} /></span>
      {#if page?.revision && !page.total}<h2>No matches for these filters</h2><button onclick={clear}>Clear filters</button>
      {:else if search?.status === 'running'}<h2>Waiting for peer replies…</h2>
      {:else if search?.status === 'expired'}<h2>Run the search again to get fresh results</h2>
      {:else if search?.partial_reason === 'connection_lost'}<h2>Soulseek connection lost</h2>
      {:else if search}<h2>No results found</h2>
      {:else if !online && status}<h2>Connect to Soulseek</h2><a class="button" href="#settings">Open settings</a>
      {:else}<h2>Start a search</h2><p class="muted">{status?.session.state === 'demo' ? 'Search for Night Atlas to explore the demo library.' : 'Enter a title, artist, or filename to see available sources. Add a username to search only that peer.'}</p>{/if}
      {#if !search && history.length}<div class="row recent">{#each history.slice(0, 4) as s (s.id)}<button onclick={() => openSearch(s)}>{s.query}</button>{/each}</div>{/if}
    </div>
  {/each}
  {#if page?.next_cursor}<div class="more"><button onclick={() => load(page?.next_cursor)}>Load more files</button></div>{/if}
</div>

{#if selection.length}
  <div class="queuebar">
    <div class="selection-count"><strong>{selection.length} selected</strong><small>{bytes(selection.reduce((n, f) => n + f.size, 0))}{hiddenCount ? ' · ' + hiddenCount + ' hidden' : ''}</small></div>
    <button class="text-button" onclick={() => selection = []}>Clear selection</button>
    <label class="destination"><span>Destination</span><select aria-label="Destination" bind:value={destination}>{#each destinations as d}<option value={d}>{title(d)}</option>{/each}</select></label>
    <button class="primary" disabled={busy || !destination} onclick={() => queue(selection)}>Queue {selection.length} {selection.length === 1 ? 'file' : 'files'}</button>
  </div>
{/if}

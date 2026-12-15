<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import { api, bytes, title, groups, availability, quality } from './model'
  import type { Status, Result, Search, Page, Filters, Preset, Browse, View, Job } from './model'

  let { status, online, updates, prefill, onPrefill, notify, showError }: {
    status?: Status; online: boolean; updates?: { type: string; data: unknown }; prefill: string;
    onPrefill: () => void; notify: (text: string, job?: string) => void; showError: (e: unknown) => void
  } = $props()
  const views: View[] = ['tracks', 'albums', 'files']
  const formats = ['flac', 'mp3', 'wav', 'aac', 'm4a', 'ogg', 'opus', 'ape', 'alac']
  let query = $state('')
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
  let browseSelection = $state<Result[]>([])
  let destination = $state('music')
  let list: HTMLDivElement
  let rid = 0
  let queueKey = ''
  let queueFingerprint = ''
  let presets = $state<Preset[]>([])
  let presetName = $state('')
  let presetOpen = $state(false)
  let browse = $state<Browse>()
  let browseFolder = $state('')
  let musicOnly = $state(true)
  let browsePage = $state(0)
  let browseFiles = $derived((browse?.files || []).filter(f => (!musicOnly || formats.includes(f.format)) && (!browseFolder || f.folder === browseFolder)))
  let browseFolders = $derived([...new Set((browse?.files || []).map(f => f.folder))].sort())
  let displayRows = $derived(groups(rows, view))
  let selected = $derived(browse ? browseSelection : selection)
  let hiddenCount = $derived(selection.filter(f => !rows.some(r => r.id === f.id)).length)
  let pendingCount = $derived(Math.max(0, (search?.count || 0) - (page?.revision || 0)))
  let destinations = $derived(status?.destinations || ['music'])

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
    if (!destinations.includes(destination)) destination = destinations[0] || ''
  })
  $effect(() => {
    if (prefill) untrack(() => { query = prefill; onPrefill(); void start() })
  })
  async function options() {
    try { [presets, history] = await Promise.all([api<Preset[]>('/presets'), api<Search[]>('/searches')]) } catch (e) { showError(e) }
  }
  function applyUpdate(update: {type: string; data: unknown}) {
    if (!search) return
    if (update.type === 'reset') { void load(); return }
    const next = update.data as Search
    if (next.id !== search.id) return
    if (next.count >= search.count) search = next
    if (next.count === page?.revision) return
    if (!selection.length && !expanded.length && (list?.scrollTop || 0) < 4 && !list?.contains(document.activeElement)) void load()
    else pending = true
  }
  async function start() {
    if (!query.trim() || busy) return
    busy = true
    try { openSearch(await api('/searches', 'POST', { query, filters })); void options() }
    catch (e) { showError(e) }
    finally { busy = false }
  }
  function openSearch(next: Search) {
    search = next; query = next.query; selection = []; expanded = []; rows = []; page = undefined; pending = false
    void load()
  }
  async function stop() {
    if (!search) return
    try { search = await api('/searches/' + search.id, 'DELETE') }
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
      if (data.search.count >= search.count) search = data.search
      pending = search.count > data.revision
    } catch (e) { if (id === rid) showError(e) }
  }
  function setView(v: View) { view = v; expanded = []; localStorage.setItem('soulseekarr.view', v) }
  function pick(rows: Result[]) {
    const before = browse ? browseSelection : selection
    const ids = new Set(rows.map(r => r.id))
    const all = rows.every(r => before.some(old => old.id === r.id))
    const additions = rows.filter(r => !r.queued_job && !before.some(old => old.id === r.id))
    if (!all && before.length + additions.length > 100) { notify('Select up to 100 files per transfer.'); return }
    if (!all && before.length && additions.some(f => f.peer !== before[0].peer)) { notify('Choose files from one peer per transfer.'); return }
    const after = all ? before.filter(f => !ids.has(f.id)) : [...before, ...additions]
    if (browse) browseSelection = after; else selection = after
  }
  async function queue() {
    if (!selected.length || (!browse && !search) || busy) return
    const req = { ...(browse ? { browse_id: browse.id } : { search_id: search!.id }), result_ids: selected.map(f => f.id), destination_profile: destination }
    const fingerprint = JSON.stringify(req)
    if (fingerprint !== queueFingerprint) { queueFingerprint = fingerprint; queueKey = crypto.randomUUID?.() || Date.now() + '-' + Math.random() }
    busy = true
    try {
      const j = await api<Job>('/transfers', 'POST', req, { 'Idempotency-Key': queueKey })
      notify(selected.length + (selected.length === 1 ? ' file queued' : ' files queued'), j.id)
      if (browse) { browseSelection = []; browse = undefined } else { selection = []; void load() }
    } catch (e) { showError(e) }
    finally { busy = false }
  }
  async function browsePeer(r: Result) {
    browseSelection = []; browseFolder = r.folder; musicOnly = true; browsePage = 0
    try {
      const b = await api<Browse>('/browse', 'POST', { peer: r.peer })
      browse = b
      for (let i = 0; i < 65; i++) {
        await new Promise(resolve => setTimeout(resolve, 450))
        if (browse?.id !== b.id) return
        browse = await api<Browse>('/browse/' + b.id)
        if (browse.status !== 'running') break
      }
    } catch (e) { showError(e) }
  }
  function apply() { filters = $state.snapshot(draft); filtersOpen = false; void load() }
  function clear() { filters = {}; draft = {}; void load() }
  async function savePreset() {
    try {
      presets = [...presets, await api<Preset>('/presets', 'POST', { name: presetName, query, filters, sort, view })]
      presetName = ''; presetOpen = false; notify('Preset saved')
    } catch (e) { showError(e) }
  }
  function pickPreset(p: Preset) {
    query = p.query; sort = p.sort; setView(p.view); filters = p.filters; draft = { ...p.filters }; presetOpen = false; void start()
  }
  async function removePreset(p: Preset) {
    try { await api('/presets/' + p.id, 'DELETE'); presets = presets.filter(x => x.id !== p.id) }
    catch (e) { showError(e) }
  }
</script>
<form class="searchbar" onsubmit={(e) => { e.preventDefault(); void start() }}>
  <label class="searchfield"><Icon name="Search" size={19} /><input aria-label="Search Soulseek" placeholder={status?.session.state === 'demo' ? 'Try Night Atlas or Meridian' : 'Artist, album, track, or filename'} bind:value={query} minlength="2" maxlength="300" required /></label>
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
    <button class:active={filtersOpen || Object.keys(filters).length > 0} onclick={() => { draft = $state.snapshot(filters); filtersOpen = !filtersOpen }}><Icon name="Settings" size={16} /> Filters</button>
    <label class="sr-only" for="sort">Sort results</label>
    <select id="sort" bind:value={sort} onchange={() => load()} title="Recommended prioritizes free slots, shorter queues, and reported upload speed">
      <option value="recommended">Recommended</option><option value="fastest">Fastest</option><option value="queue">Shortest queue</option><option value="name">Name</option>
    </select>
  </div>
</div>
{#if filtersOpen}
  <form class="panel filter-form" onsubmit={(e) => { e.preventDefault(); apply() }}>
    <label>Format <select value={draft.extensions?.[0] || ''} onchange={(e) => draft.extensions = e.currentTarget.value ? [e.currentTarget.value] : undefined}><option value="">Any format</option>{#each formats as f}<option value={f}>{f.toUpperCase()}</option>{/each}</select></label>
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
    <div class="row wrap"><span>{(page?.total || 0).toLocaleString()} matching files</span>{#if search.status === 'running'}<span class="status-live"><span class="dot online"></span> Searching</span><button class="text-button" onclick={stop}>Stop</button>{/if}{#if search.partial_reason}<span class="warning">Partial results · {title(search.partial_reason)}</span>{/if}</div>
    {#if pending}<button onclick={() => load()}>Show {pendingCount || ''} new results</button>{/if}
  {:else}<span>Search results</span>{/if}
</div>

{#snippet row(r: Result, name: string, subtitle: string, candidates: Result[], key: string, canExpand: boolean, child: boolean)}
  {@const checked = candidates.every(f => selection.some(p => p.id === f.id))}
  <div class="result-grid result-row" class:source={child} class:selected-row={checked}>
    <span class="row select-cell">{#if canExpand}<button class="disclose" class:open={expanded.includes(key)} aria-label={'Expand ' + name} aria-expanded={expanded.includes(key)} onclick={() => expanded = expanded.includes(key) ? expanded.filter(v => v !== key) : [...expanded, key]}><Icon name="chevron" size={14} /></button>{:else}<span class="disclose spacer"></span>{/if}<input type="checkbox" checked={checked} disabled={candidates.every(x => x.queued_job)} aria-label={'Select ' + name} onclick={() => pick(candidates)} /></span>
    <div class="name-cell"><strong>{name}</strong><span>{subtitle}</span>{#if r.queued_job}<a href={'#transfers/' + r.queued_job}>Already queued</a>{/if}</div>
    <div class="format-cell"><span class="format">{r.format.toUpperCase() || 'FILE'}</span><small>{quality(r)}</small></div>
    <div class="availability" class:positive={r.free_slot}>{availability(r)}</div>
    <div class="numeric secondary">{r.speed == null ? '—' : bytes(r.speed) + '/s'}</div>
    <div class="numeric secondary">{bytes(r.size)}</div>
    {#if !canExpand}<button class="row-browse text-button" onclick={() => browsePeer(r)} aria-label={'Browse ' + r.peer}>Browse</button>{:else}<span></span>{/if}
  </div>
{/snippet}

<div class="results scroller" bind:this={list}>
  <div class="result-head result-grid"><span></span><span>Title / Folder</span><span>Format</span><span>Availability</span><span>Reported speed</span><span>Size</span><span></span></div>
  {#each displayRows as group (group.id)}
    {@const first = group.rows[0]}
    {@const multi = group.rows.length > 1}
    {@const candidates = view === 'tracks' && multi ? [first] : group.rows.filter(r => r.peer === first.peer && r.folder === first.folder)}
    {@render row(first, group.name, (multi ? [...new Set(group.rows.map(r => r.peer))].length + ' sources' : first.peer) + (group.sub ? ' · ' + group.sub : ''), candidates, group.id, multi, false)}
    {#if expanded.includes(group.id)}
      {#each group.rows as r (r.id)}{@render row(r, r.name, r.peer + ' · ' + r.folder, [r], r.id, false, true)}{/each}
    {/if}
  {:else}
    <div class="empty">
      <span class="empty-icon"><Icon name="Search" size={26} /></span>
      {#if search?.status === 'running'}<h2>Looking for files…</h2>
      {:else if search?.count && !rows.length}<h2>No matches for these filters</h2><button onclick={clear}>Clear filters</button>
      {:else if search}<h2>No results found</h2>
      {:else if !online && status}<h2>Connect to Soulseek</h2><a class="button" href="#settings">Open settings</a>
      {:else}<h2>Start a search</h2><p class="muted">{status?.session.state === 'demo' ? 'Search for Night Atlas to explore the demo library.' : 'Enter a title, artist, or filename to see available sources.'}</p>{/if}
      {#if !search && history.length}<div class="row recent">{#each history.slice(0, 4) as s (s.id)}<button onclick={() => openSearch(s)}>{s.query}</button>{/each}</div>{/if}
    </div>
  {/each}
  {#if page?.next_cursor}<div class="more"><button onclick={() => load(page?.next_cursor)}>Load more files</button></div>{/if}
</div>

{#if browse}
  <div class="shade" role="presentation">
    <div class="panel browse" role="dialog" aria-label="Browse peer" tabindex="-1">
      <div class="row spread"><h2>{browse.peer} shares</h2><button class="icon-button" aria-label="Close peer browse" onclick={() => browse = undefined}><Icon name="close" /></button></div>
      {#if browse.status === 'running'}<p class="muted">Waiting for the peer’s share list…</p>
      {:else if browse.error}<p class="alert">{browse.error}</p>
      {:else}
        <div class="row wrap">
          <select aria-label="Remote folder" bind:value={browseFolder} onchange={() => browsePage = 0}><option value="">All folders</option>{#if browseFolder && !browseFolders.includes(browseFolder)}<option value={browseFolder}>{browseFolder}</option>{/if}{#each browseFolders as f}<option value={f}>{f}</option>{/each}</select>
          <label class="check-label"><input type="checkbox" bind:checked={musicOnly} onchange={() => browsePage = 0} /> Music only</label>
        </div>
        <div class="browse-files scroller">
          {#each browseFiles.slice(browsePage * 80, (browsePage + 1) * 80) as f (f.id)}
            <label class="browse-row"><input type="checkbox" aria-label={'Select ' + f.name} checked={browseSelection.some(r => r.id === f.id)} onclick={() => pick([f])} /><span>{f.name}<small>{f.folder}</small></span><small>{bytes(f.size)}</small></label>
          {:else}<p class="muted">No files in this view.</p>{/each}
        </div>
        {#if browseFiles.length > 80}<div class="row"><button disabled={!browsePage} onclick={() => browsePage--}>Previous</button><button disabled={(browsePage + 1) * 80 >= browseFiles.length} onclick={() => browsePage++}>Next</button></div>{/if}
      {/if}
    </div>
  </div>
{/if}
{#if selected.length}
  <div class="queuebar">
    <div class="selection-count"><strong>{selected.length} selected</strong><small>{bytes(selected.reduce((n, f) => n + f.size, 0))}{!browse && hiddenCount ? ' · ' + hiddenCount + ' hidden' : ''}</small></div>
    <button class="text-button" onclick={() => { if (browse) browseSelection = []; else selection = [] }}>Clear selection</button>
    <label class="destination"><span>Destination</span><select aria-label="Destination" bind:value={destination}>{#each destinations as d}<option value={d}>{title(d)}</option>{/each}</select></label>
    <button class="primary" disabled={busy || !destination} onclick={queue}>Queue {selected.length} {selected.length === 1 ? 'file' : 'files'}</button>
  </div>
{/if}

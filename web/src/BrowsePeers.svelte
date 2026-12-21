<script lang="ts">
  import { onMount, onDestroy, untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import { api, bytes, RequestError, createTransferQueue, audioFormats, states, fileAction, retryFile } from './model'
  import type { Browse, BrowseTarget, Result, QueuedSource, Job } from './model'

  let { online, shown, target, notify, destination = $bindable() }: {
    online: boolean; shown: boolean; target?: BrowseTarget; notify: (text: string, job?: string) => void; destination: string
  } = $props()

  type PeerView = {
    peer: string; folder: string; page: number; formats: string[]; selection: Result[];
    loading: boolean; queueing: boolean; expanding: boolean; refreshingQueued?: boolean; queuedRevision?: number; enqueue: ReturnType<typeof createTransferQueue>;
    filter: string; selectedOnly: boolean; hidePartial: boolean; pathDraft: string; pathEditing: boolean; fetchedFolders: string[];
    listing?: Browse; error?: string; folderUnavailable?: boolean
  }
  type TreeNode = { name: string; path: string; children: TreeNode[] }
  type HistoryEntry = { peer: string; accessedAt: string }

  const favoriteKey = 'soulseekarr.favorite-peers'
  const historyKey = 'soulseekarr.browse-history'
  const treeWidthKey = 'soulseekarr.browse-tree-width'
  const formats = [...audioFormats]
  const order = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
  const pageSize = 80
  const historyLimit = 40
  const dates = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
  let alive = true
  let username = $state('')
  let active = $state('')
  let peers = $state<PeerView[]>([])
  let favorites = $state<string[]>([])
  let history = $state<HistoryEntry[]>([])
  let historyOpen = $state(false)
  let filterMenuOpen = $state(false)
  let treeWidth = $state(200)
  let expanded = $state<string[]>([])
  let clickTimer: ReturnType<typeof setTimeout> | undefined
  let current = $derived(peers.find(peer => peer.peer === active))
  let recent = $derived(peers.filter(peer => !favorites.includes(peer.peer)))
  let files = $derived(current?.listing?.files || [])
  let folder = $derived(current?.folder || '')
  let query = $derived((current?.filter || '').trim().toLowerCase())
  function accepts(peer: PeerView, format: string) {
    return !peer.formats.length || peer.formats.includes(format)
  }
  function toggleFormat(peer: PeerView, format: string) {
    peer.formats = peer.formats.includes(format) ? peer.formats.filter(item => item !== format) : [...peer.formats, format]
    peer.page = 0
  }
  function resizeTree(event: PointerEvent) {
    const startX = event.clientX
    const start = treeWidth
    const move = (next: PointerEvent) => {
      treeWidth = Math.min(420, Math.max(140, start + next.clientX - startX))
    }
    const stop = () => {
      document.removeEventListener('pointermove', move)
      document.removeEventListener('pointerup', stop)
      try { localStorage.setItem(treeWidthKey, String(treeWidth)) } catch { /* Keep the session width. */ }
    }
    document.addEventListener('pointermove', move)
    document.addEventListener('pointerup', stop)
  }
  $effect(() => {
    active
    filterMenuOpen = false
  })
  $effect(() => {
    if (!filterMenuOpen) return
    const close = (event: MouseEvent) => {
      if (!(event.target instanceof Element) || !event.target.closest('.browse-filter-menu')) filterMenuOpen = false
    }
    const dismiss = (event: KeyboardEvent) => { if (event.key === 'Escape') filterMenuOpen = false }
    document.addEventListener('pointerdown', close)
    document.addEventListener('keydown', dismiss)
    return () => {
      document.removeEventListener('pointerdown', close)
      document.removeEventListener('keydown', dismiss)
    }
  })
  let folders = $derived.by(() => {
    if (current?.selectedOnly) return [] as string[]
    const prefix = folder ? folder + '/' : ''
    const names = new Set<string>()
    for (const file of files) {
      if (file.folder.startsWith(prefix)) {
        const name = file.folder.slice(prefix.length).split('/')[0]
        if (name && matchesFolder(name, prefix + name)) names.add(name)
      }
    }
    return [...names].sort(order.compare)
  })
  let tree = $derived.by(() => filterTree(buildTree(files), query))
  let visible = $derived.by(() => {
    const list = current?.selectedOnly
      ? [...(current?.selection || [])]
      : files.filter(f => f.folder === folder && (!current || accepts(current, f.format)))
    return list
      .filter(f => matches(f.name) || (current?.selectedOnly && matches(f.folder)))
      .sort((a, b) => order.compare(a.name, b.name))
  })
  let crumbs = $derived(folder ? folder.split('/') : [])
  let selectedBytes = $derived((current?.selection || []).reduce((n, file) => n + file.size, 0))

  onMount(() => {
    const width = Number(localStorage.getItem(treeWidthKey))
    if (Number.isFinite(width)) treeWidth = Math.min(420, Math.max(140, width))
    try {
      const saved: unknown = JSON.parse(localStorage.getItem(favoriteKey) || '[]')
      if (Array.isArray(saved)) favorites = [...new Set(saved.filter(name => typeof name === 'string' && name.length > 0 && name.length <= 64))]
    } catch { /* A corrupt or unavailable preference leaves the session usable. */ }
    try {
      const saved: unknown = JSON.parse(localStorage.getItem(historyKey) || '[]')
      if (Array.isArray(saved)) {
        history = saved
          .filter((entry): entry is HistoryEntry => !!entry && typeof entry === 'object' && typeof (entry as HistoryEntry).peer === 'string' && typeof (entry as HistoryEntry).accessedAt === 'string')
          .filter(entry => entry.peer.length > 0 && entry.peer.length <= 64)
          .slice(0, historyLimit)
      }
    } catch { /* History stays empty when storage is unavailable. */ }
  })
  onDestroy(() => { alive = false; clearTimeout(clickTimer) })
  $effect(() => {
    const next = target
    if (next) untrack(() => open(next.peer, next.folder))
  })
  $effect(() => {
    const peer = current
    if (!shown || !peer) return
    untrack(() => void refreshQueued(peer))
    const timer = setInterval(() => void refreshQueued(peer), 2000)
    return () => clearInterval(timer)
  })
  $effect(() => {
    const path = folder
    if (!path) return
    const parents: string[] = []
    const parts = path.split('/')
    for (let i = 0; i < parts.length; i++) parents.push(parts.slice(0, i + 1).join('/'))
    const missing = parents.filter(entry => !expanded.includes(entry))
    if (missing.length) expanded = [...expanded, ...missing]
  })

  function matches(text: string) {
    return !query || text.toLowerCase().includes(query)
  }
  function matchesFolder(name: string, path: string) {
    if (matches(name)) return true
    const prefix = path + '/'
    return files.some(file => (file.folder === path || file.folder.startsWith(prefix)) && (matches(file.name) || matches(file.folder)))
  }
  function normalizeRemotePath(value: string) {
    const parts = value.replaceAll('\\', '/').split('/').map(part => part.trim()).filter(part => part && part !== '.')
    if (parts.some(part => part === '..') || parts.join('/').length > 512) return
    return parts.join('/')
  }
  function folderLoaded(peer: PeerView, path: string) {
    return !path || !!peer.listing?.files.some(file => file.folder === path || file.folder.startsWith(path + '/'))
  }
  function buildTree(listing: Result[]): TreeNode[] {
    const root: TreeNode[] = []
    const index = new Map<string, TreeNode>()
    for (const file of listing) {
      const parts = file.folder.split('/').filter(Boolean)
      let parent = ''
      let nodes = root
      for (const name of parts) {
        const path = parent ? parent + '/' + name : name
        let node = index.get(path)
        if (!node) {
          node = { name, path, children: [] }
          index.set(path, node)
          nodes.push(node)
          nodes.sort((a, b) => order.compare(a.name, b.name))
        }
        parent = path
        nodes = node.children
      }
    }
    return root
  }
  function filterTree(nodes: TreeNode[], q: string): TreeNode[] {
    if (!q) return nodes
    const out: TreeNode[] = []
    for (const node of nodes) {
      const children = filterTree(node.children, q)
      if (node.name.toLowerCase().includes(q) || children.length) out.push({ ...node, children })
    }
    return out
  }
  function move(peer: PeerView, path: string) {
    peer.folder = path
    peer.pathDraft = path
    peer.pathEditing = false
    peer.page = 0
    peer.folderUnavailable = false
    peer.selectedOnly = false
  }
  async function openPath(peer: PeerView, raw: string) {
    const path = normalizeRemotePath(raw)
    if (path === undefined) {
      peer.error = 'Enter a remote folder path without ..'
      return
    }
    move(peer, path)
    await ensureFolder(peer)
  }
  async function ensureFolder(peer: PeerView) {
    const listing = peer.listing
    if (!peer.folder || peer.loading || !listing || (listing.status !== 'completed' && listing.status !== 'partial')) return
    const loaded = folderLoaded(peer, peer.folder)
    if (loaded && (listing.status !== 'partial' || peer.fetchedFolders.includes(peer.folder))) return
    if (online) await loadMore(peer, true)
    if (folderLoaded(peer, peer.folder) && !peer.fetchedFolders.includes(peer.folder)) peer.fetchedFolders = [...peer.fetchedFolders, peer.folder]
    peer.folderUnavailable = !folderLoaded(peer, peer.folder)
  }
  function remember(name: string) {
    const accessedAt = new Date().toISOString()
    history = [{ peer: name, accessedAt }, ...history.filter(entry => entry.peer !== name)].slice(0, historyLimit)
    try { localStorage.setItem(historyKey, JSON.stringify(history)) }
    catch { /* History remains in memory for this session. */ }
  }
  function open(name: string, path?: string) {
    let peer = peers.find(entry => entry.peer === name)
    if (!peer) {
      peers = [{
        peer: name, folder: path || '', page: 0, formats: [...formats], selection: [],
        loading: false, queueing: false, expanding: false, enqueue: createTransferQueue(),
        filter: '', selectedOnly: false, hidePartial: false, pathDraft: path || '', pathEditing: false, fetchedFolders: [],
      }, ...peers].slice(0, 12)
      peer = peers[0]
    } else if (path !== undefined) {
      move(peer, path)
    }
    active = name
    remember(name)
    if (!peer.listing || Date.now() - Date.parse(peer.listing.created_at) >= 300_000) void load(peer)
    else void ensureFolder(peer)
  }
  function close(name: string) {
    peers = peers.filter(peer => peer.peer !== name)
    if (active === name) active = peers[0]?.peer || ''
  }
  function removeHistory(name: string) {
    history = history.filter(entry => entry.peer !== name)
    try { localStorage.setItem(historyKey, JSON.stringify(history)) }
    catch { /* Ignore persistence failures. */ }
  }
  async function load(peer: PeerView) {
    if (peer.loading || peer.queueing || peer.expanding) return
    peer.loading = true
    peer.error = undefined
    peer.hidePartial = false
    try {
      let listing = await api<Browse>('/browse', 'POST', { peer: peer.peer })
      const deadline = Date.now() + 35_000
      while (listing.status === 'running' && Date.now() < deadline) {
        await new Promise(resolve => setTimeout(resolve, 700))
        if (!alive || !peers.includes(peer)) return
        listing = await api<Browse>('/browse/' + listing.id)
      }
      if (listing.status === 'running') throw new Error('The share list is taking longer than expected. Try refreshing.')
      peer.listing = listing
      peer.fetchedFolders = []
      peer.page = 0
      const selected = new Set(peer.selection.map(file => file.id))
      peer.selection = listing.files.filter(file => selected.has(file.id) && !file.queued_job)
    } catch (e) {
      peer.error = e instanceof Error ? e.message : 'Could not load this peer’s share list.'
    } finally {
      peer.loading = false
    }
    if (peer.listing) await ensureFolder(peer)
  }
  async function loadMore(peer: PeerView, quiet = false) {
    if (!peer.listing || !peer.folder || peer.loading || peer.queueing || peer.expanding || !online) return
    peer.expanding = true
    peer.error = undefined
    const before = peer.listing.files.length
    try {
      const listing = await api<Browse>('/browse/' + peer.listing.id + '/folder', 'POST', { folder: peer.folder })
      peer.listing = listing
      peer.hidePartial = false
      const selected = new Set(peer.selection.map(file => file.id))
      peer.selection = listing.files.filter(file => selected.has(file.id) && !file.queued_job)
      peer.folderUnavailable = !folderLoaded(peer, peer.folder)
      if (!peer.fetchedFolders.includes(peer.folder)) peer.fetchedFolders = [...peer.fetchedFolders, peer.folder]
      const added = listing.files.length - before
      if (!quiet) notify(added > 0 ? added + (added === 1 ? ' file loaded from peer' : ' files loaded from peer') : 'No additional files in this folder.')
    } catch (e) {
      peer.error = e instanceof RequestError && e.status === 404 ? 'This share list expired. Refresh it before loading more.' :
        e instanceof Error ? e.message : 'Could not load this folder from the peer.'
    } finally {
      peer.expanding = false
    }
  }
  function favorite(peer: string) {
    favorites = favorites.includes(peer) ? favorites.filter(name => name !== peer) : [...favorites, peer]
    try { localStorage.setItem(favoriteKey, JSON.stringify(favorites)) }
    catch { notify('Favorites are available for this session.') }
  }
  function select(peer: PeerView, file: Result) {
    if (peer.selection.some(item => item.id === file.id)) {
      peer.selection = peer.selection.filter(item => item.id !== file.id)
      if (!peer.selection.length) peer.selectedOnly = false
    } else if (peer.selection.length >= 100) notify('Select up to 100 files per transfer.')
    else peer.selection = [...peer.selection, file]
  }
  function toggleTree(path: string) {
    expanded = expanded.includes(path) ? expanded.filter(entry => entry !== path) : [...expanded, path]
  }
  function onTreeLabelClick(node: TreeNode) {
    clearTimeout(clickTimer)
    clickTimer = setTimeout(() => { if (current) void openPath(current, node.path) }, 250)
  }
  function onTreeLabelDblClick(node: TreeNode) {
    clearTimeout(clickTimer)
    if (node.children.length) toggleTree(node.path)
  }
  function folderFiles(peer: PeerView, path: string) {
    const prefix = path ? path + '/' : ''
    return (peer.listing?.files || []).filter(file =>
      (file.folder === path || file.folder.startsWith(prefix)) &&
      accepts(peer, file.format) &&
      !file.queued_job)
  }
  function queueFolder(peer: PeerView, path: string) {
    const selected = folderFiles(peer, path)
    if (!selected.length) {
      notify(peer.formats.length ? 'No matching audio files in this folder.' : 'No files in this folder.')
      return
    }
    if (selected.length > 100) {
      notify('Select up to 100 files per transfer.')
      return
    }
    void queue(peer, selected)
  }
  function updateQueued(peer: PeerView, sources: Record<string, QueuedSource>) {
    if (!peer.listing) return
    let changed = false
    const files = peer.listing.files.map(file => {
      const source = sources[file.id]
      if (file.queued_job === source?.queued_job && file.queued_job_status === source?.queued_job_status && file.queued_file_status === source?.queued_file_status) return file
      changed = true
      return { ...file, queued_job: source?.queued_job, queued_job_status: source?.queued_job_status, queued_file_status: source?.queued_file_status }
    })
    if (!changed) return
    peer.listing.files = files
    peer.selection = peer.selection.filter(file => !sources[file.id])
    if (!peer.selection.length) peer.selectedOnly = false
  }
  async function refreshQueued(peer: PeerView) {
    if (!peer.listing || peer.loading || peer.expanding || peer.queueing || peer.refreshingQueued) return
    const listing = peer.listing.id
    const revision = peer.queuedRevision
    peer.refreshingQueued = true
    try {
      const sources = await api<Record<string, QueuedSource>>('/transfers/sources?peer=' + encodeURIComponent(peer.peer))
      if (alive && peers.includes(peer) && peer.listing?.id === listing && peer.queuedRevision === revision && !peer.queueing) updateQueued(peer, sources)
    } catch { /* Keep the last known transfer status. */ }
    finally { peer.refreshingQueued = false }
  }
  function applyJob(peer: PeerView, job: Job) {
    if (!peer.listing) return
    peer.queuedRevision = (peer.queuedRevision || 0) + 1
    const changedFiles = new Map(job.files.map(file => [file.id, file.status]))
    peer.listing.files = peer.listing.files.map(file => changedFiles.has(file.id)
      ? { ...file, queued_job: job.id, queued_job_status: job.status, queued_file_status: changedFiles.get(file.id) }
      : file)
  }
  function queuedLabel(file: Result) {
    if (file.queued_file_status === 'completed') return 'Downloaded'
    return states[file.queued_file_status || ''] || 'Already queued'
  }
  async function startExistingFile(peer: PeerView, file: Result) {
    if (!file.queued_job || peer.queueing) return
    peer.queueing = true
    peer.error = undefined
    try {
      const job = await retryFile(file.queued_job, file.id)
      applyJob(peer, job)
      notify('Selected file queued next', job.id)
    } catch (e) {
      peer.error = e instanceof RequestError && e.status === 409 ? 'This transfer is already running or the file is complete. Open the transfer to check its status.' : e instanceof Error ? e.message : 'Could not retry this file.'
    } finally {
      peer.queueing = false
      void refreshQueued(peer)
    }
  }
  async function queue(peer: PeerView, selected: Result[]) {
    if (!peer.listing || !selected.length || !destination || peer.loading || peer.queueing || peer.expanding) return
    peer.queueing = true
    peer.error = undefined
    try {
      const job = await peer.enqueue({ browse_id: peer.listing.id }, selected, destination)
      const ids = new Set(selected.map(file => file.id))
      peer.selection = peer.selection.filter(file => !ids.has(file.id))
      applyJob(peer, job)
      notify(selected.length + (selected.length === 1 ? ' file queued' : ' files queued'), job.id)
    } catch (e) {
      peer.error = e instanceof RequestError && e.status === 404 ? 'This share list expired. Refresh it before queueing files.' :
        e instanceof Error ? e.message : 'Could not queue these files.'
    } finally {
      peer.queueing = false
    }
  }
</script>

{#snippet peerButton(name: string, closable = false)}
  <div class="browse-peer-item" class:active={active === name}>
    <button type="button" class:active={active === name} aria-pressed={active === name} onclick={() => open(name)}>
      <span>{name}</span>
      {#if peers.some(peer => peer.peer === name && peer.loading)}<small>Loading…</small>{/if}
    </button>
    {#if closable}
      <button type="button" class="icon-button browse-peer-close" aria-label={'Close ' + name} title={'Close ' + name} onclick={() => close(name)}><Icon name="close" size={14} /></button>
    {/if}
  </div>
{/snippet}

{#snippet treeNodes(nodes: TreeNode[], depth: number)}
  {#each nodes as node (node.path)}
    {@const open = expanded.includes(node.path)}
    {@const currentFolder = folder === node.path}
    <div class="browse-tree-row" class:current={currentFolder} style:--depth={depth}>
      {#if node.children.length}
        <button class="disclose" class:open aria-label={(open ? 'Collapse ' : 'Expand ') + node.name} aria-expanded={open} onclick={() => toggleTree(node.path)}><Icon name="chevron" size={12} /></button>
      {:else}
        <span class="disclose spacer"></span>
      {/if}
        <button type="button" class="browse-tree-icon" aria-label={(node.children.length ? (open ? 'Collapse ' : 'Expand ') : 'Open ') + node.name} onclick={() => node.children.length ? toggleTree(node.path) : current && void openPath(current, node.path)}>
        <Icon name="Shares" size={15} />
      </button>
      <button type="button" class="browse-tree-label" aria-label={'Tree folder ' + node.name} aria-current={currentFolder ? 'location' : undefined} onclick={() => onTreeLabelClick(node)} ondblclick={() => onTreeLabelDblClick(node)}>
        <span aria-hidden="true">{node.name}</span>
      </button>
    </div>
    {#if open && node.children.length}
      {@render treeNodes(node.children, depth + 1)}
    {/if}
  {/each}
{/snippet}

<div class="panel chat-layout peer-browser">
  <aside class="chat-sidebar" aria-label="Peers">
    <form class="browse-find" onsubmit={(event) => { event.preventDefault(); if (username.trim()) open(username.trim()); username = '' }}>
      <label class="browse-find-field" for="browse-peer-username">
        <span class="sr-only">Find a peer</span>
        <input id="browse-peer-username" bind:value={username} placeholder="Soulseek username" maxlength="64" required />
        <button type="submit" class="icon-button" disabled={!online} aria-label="Find peer" title="Find peer"><Icon name="Search" size={16} /></button>
      </label>
    </form>
    <div class="chat-people">
      {#if favorites.length}
        <h3>Favorites</h3>
        {#each favorites as peer (peer)}{@render peerButton(peer)}{/each}
      {/if}
      {#if recent.length}
        <h3>Recent</h3>
        {#each recent as peer (peer.peer)}{@render peerButton(peer.peer, true)}{/each}
      {/if}
      <h3>History</h3>
      <button type="button" class="browse-history-open" onclick={() => historyOpen = true} disabled={!history.length}>
        <span>{history.length ? 'View browse history' : 'No browse history'}</span>
        {#if history.length}<small>{history.length}</small>{/if}
      </button>
    </div>
  </aside>
  {#if current}
    {@const peer = current}
    {@const starred = favorites.includes(peer.peer)}
    <section class="browse-main" aria-label={'Shares from ' + peer.peer}>
      <header class="browse-toolbar">
        <div class="chat-heading browse-peer-bar row spread">
          <div class="row browse-peer-title">
            <h2 class:starred>{peer.peer}</h2>
            <button type="button" class="browse-favorite" class:starred aria-pressed={starred} aria-label={(starred ? 'Unfavorite ' : 'Favorite ') + peer.peer} title={(starred ? 'Unfavorite ' : 'Favorite ') + peer.peer} onclick={() => favorite(peer.peer)}><Icon name="star" size={16} /></button>
          </div>
          <button type="button" class="icon-button" aria-label={'Close ' + peer.peer} title={'Close ' + peer.peer} onclick={() => close(peer.peer)}><Icon name="close" size={16} /></button>
        </div>
        <div class="browse-address row wrap">
          <button class="icon-button" aria-label="Refresh share list" title="Refresh share list" disabled={peer.loading || peer.queueing || peer.expanding || !online} onclick={() => load(peer)}><Icon name="refresh" size={18} /></button>
          {#if peer.listing?.status === 'completed' || peer.listing?.status === 'partial'}
            <div class="browse-path row">
              {#if peer.pathEditing}
                <form class="browse-path-form" onsubmit={(event) => { event.preventDefault(); void openPath(peer, peer.pathDraft) }}>
                  <input aria-label="Remote folder path" placeholder="Folder path, for example automated/aespa" bind:value={peer.pathDraft} maxlength="512" onkeydown={(event) => { if (event.key === 'Escape') { peer.pathEditing = false; peer.pathDraft = folder } }} />
                  <button type="submit" class="icon-button" aria-label="Open remote folder" title="Open remote folder" disabled={peer.loading || peer.expanding || !online}><Icon name="chevron" size={16} /></button>
                </form>
              {:else}
                <nav class="row wrap browse-crumbs" aria-label="Remote folder">
                  <button class="text-button" aria-current={!folder ? 'location' : undefined} onclick={() => void openPath(peer, '')}>Shared folders</button>
                  {#each crumbs as crumb, index}
                    <Icon name="chevron" size={12} />
                    <button class="text-button" aria-current={index === crumbs.length - 1 ? 'location' : undefined} onclick={() => void openPath(peer, crumbs.slice(0, index + 1).join('/'))}>{crumb}</button>
                  {/each}
                </nav>
                <button type="button" class="icon-button" aria-label="Edit remote path" title="Edit remote path" onclick={() => { peer.pathDraft = folder; peer.pathEditing = true }}><Icon name="Search" size={15} /></button>
              {/if}
              {#if folder}
                <button type="button" class="icon-button browse-load-more" aria-label={peer.expanding ? 'Loading folder' : 'Load more from peer'} title="Fetch this folder and its subfolders from the peer" disabled={peer.loading || peer.queueing || peer.expanding || !online} onclick={() => loadMore(peer)}>
                  <Icon name="plus" size={16} />
                </button>
              {/if}
            </div>
            <label class="browse-filter"><span class="sr-only">Filter folders and files</span><input type="search" placeholder="Filter folders and files" bind:value={peer.filter} oninput={() => peer.page = 0} /></label>
            <div class="browse-filter-menu" class:open={filterMenuOpen}>
              <button type="button" class="icon-button" aria-label="Browse filters" aria-haspopup="menu" aria-expanded={filterMenuOpen} title="Browse filters" onclick={() => filterMenuOpen = !filterMenuOpen}><Icon name="more" size={16} /></button>
              {#if filterMenuOpen}
                <div class="browse-filter-popover" role="menu" aria-label="Browse filters">
                  <div class="row spread wrap browse-format-actions">
                    <strong>Audio formats</strong>
                    <button type="button" class="text-button" onclick={() => { peer.formats = []; peer.page = 0 }}>None = all</button>
                  </div>
                  <p class="muted browse-format-hint">None selected shows every file. Default selects common audio formats.</p>
                  <div class="browse-format-list">
                    {#each formats as format}
                      <label class="check-label">
                        <input type="checkbox" checked={peer.formats.includes(format)} onchange={() => toggleFormat(peer, format)} /> {format.toUpperCase()}
                      </label>
                    {/each}
                  </div>
                  <button type="button" class="text-button" onclick={() => { peer.formats = [...formats]; peer.page = 0 }}>Select all audio</button>
                </div>
              {/if}
            </div>
          {/if}
        </div>
      </header>
      <div class="browse-content">
        {#if peer.loading}<p class="muted" role="status">Waiting for the peer’s share list…</p>{/if}
        {#if peer.expanding}<p class="muted" role="status">Loading this folder from the peer…</p>{/if}
        {#if peer.error || peer.listing?.error}<p class="alert" role="alert">{peer.error || peer.listing?.error}</p>{/if}
        {#if peer.listing?.status === 'partial' && !peer.hidePartial}
          <p class="warning browse-partial row spread wrap">
            <span>{#if folder}The share list was truncated. Fetch this folder to load files the first listing missed.{:else}The share list was truncated. Open a folder or enter its path to fetch it from the peer.{/if}</span>
            <span class="row">
              {#if folder}
                <button type="button" class="text-button" disabled={peer.loading || peer.queueing || peer.expanding || !online} onclick={() => loadMore(peer)}>{peer.expanding ? 'Loading…' : 'Load more'}</button>
              {/if}
              <button type="button" class="text-button" onclick={() => peer.hidePartial = true}>Dismiss</button>
            </span>
          </p>
        {/if}
        {#if peer.folderUnavailable}<p class="muted">This folder was not in the share list. Fetch it from the peer or enter another path.</p>{/if}
        {#if peer.listing?.status === 'completed' || peer.listing?.status === 'partial'}
          <div class="browse-explorer" style:--browse-tree-width="{treeWidth}px">
            <aside class="browse-tree scroller" aria-label="Folder tree">
              <button class="browse-tree-root" class:current={!folder && !peer.selectedOnly} aria-label="Tree shared folders" aria-current={!folder && !peer.selectedOnly ? 'location' : undefined} onclick={() => void openPath(peer, '')}>
                <Icon name="Browse" size={15} /><span aria-hidden="true">Shared folders</span>
              </button>
              {@render treeNodes(tree, 0)}
            </aside>
            <button type="button" class="browse-resize" aria-label="Resize folder tree" title="Drag to resize" onpointerdown={resizeTree}></button>
            <div class="browse-files scroller" aria-label="Files and folders">
              <div class="browse-file-head browse-file-grid"><span></span><span>Name</span><span>Format</span><span>Size</span><span></span></div>
              {#if peer.selectedOnly}
                <p class="muted browse-empty">Showing {visible.length} selected {visible.length === 1 ? 'file' : 'files'}.</p>
              {/if}
              {#each folders as child (child)}
                {@const path = folder ? folder + '/' + child : child}
                {@const ready = folderFiles(peer, path)}
                <div class="browse-row browse-folder browse-file-grid">
                  <button type="button" class="browse-folder-open" aria-label={child} onclick={() => void openPath(peer, path)}>
                    <span class="browse-icon" aria-hidden="true"><Icon name="Shares" size={17} /></span>
                    <span aria-hidden="true">{child}</span>
                    <small aria-hidden="true">Folder</small>
                    <small aria-hidden="true">{ready.length ? ready.length + (ready.length === 1 ? ' file' : ' files') : ''}</small>
                  </button>
                  <button type="button" class="icon-button" disabled={peer.loading || peer.queueing || !destination || !ready.length} aria-label={'Queue folder ' + child} title={'Queue folder ' + child} onclick={() => queueFolder(peer, path)}><Icon name="Transfers" size={17} /></button>
                </div>
              {/each}
              {#each visible.slice(peer.page * pageSize, (peer.page + 1) * pageSize) as file (file.id)}
                {@const existingAction = fileAction(file.queued_job_status, file.queued_file_status)}
                <div class="browse-row browse-file-grid">
                  <input type="checkbox" aria-label={'Select ' + file.name} checked={peer.selection.some(item => item.id === file.id)} disabled={!!file.queued_job} onclick={() => select(peer, file)} />
                  <span>{#if peer.selectedOnly}<small class="browse-file-path">{file.folder}</small>{/if}{file.name}{#if file.queued_job}<small><a href={'#transfers/' + file.queued_job} class:positive={file.queued_file_status === 'completed'}>{queuedLabel(file)}</a></small>{/if}</span>
                  <small>{file.format.toUpperCase() || 'FILE'}</small>
                  <small>{bytes(file.size)}</small>
                  {#if file.queued_job && existingAction}
                    <button class="icon-button" disabled={peer.loading || peer.queueing || peer.expanding} aria-label={existingAction + ' ' + file.name} title={existingAction + ' ' + file.name + ' in the existing transfer'} onclick={() => startExistingFile(peer, file)}><Icon name={existingAction === 'Retry file' ? 'refresh' : 'Transfers'} size={17} /></button>
                  {:else if file.queued_job}
                    <a class="icon-button button" href={'#transfers/' + file.queued_job} aria-label={'View transfer for ' + file.name} title={'View transfer for ' + file.name}><Icon name={file.queued_file_status === 'completed' ? 'check' : 'chevron'} size={17} /></a>
                  {:else}
                    <button class="icon-button" disabled={peer.loading || peer.queueing || !destination} aria-label={'Queue ' + file.name} title={'Queue ' + file.name} onclick={() => queue(peer, [file])}><Icon name="Transfers" size={17} /></button>
                  {/if}
                </div>
              {/each}
              {#if !folders.length && !visible.length}
                <p class="muted browse-empty">{peer.selectedOnly ? 'No selected files match this filter.' : peer.formats.length && files.some(file => file.folder === folder) ? 'No matching audio files here. Clear the format filter to see other files.' : query ? 'No folders or files match this filter.' : 'This folder has no visible files.'}</p>
                {#if folder}
                  <button type="button" class="browse-fetch" disabled={peer.loading || peer.queueing || peer.expanding || !online} onclick={() => loadMore(peer)}>{peer.expanding ? 'Fetching folder…' : 'Fetch this folder from the peer'}</button>
                {:else}
                  <button type="button" class="browse-fetch" onclick={() => { peer.pathDraft = folder; peer.pathEditing = true }}>Enter a folder path</button>
                {/if}
              {/if}
              {#if visible.length > pageSize}<div class="row browse-pager"><button disabled={!peer.page} onclick={() => peer.page--}>Previous</button><button disabled={(peer.page + 1) * pageSize >= visible.length} onclick={() => peer.page++}>Next</button></div>{/if}
            </div>
          </div>
        {/if}
      </div>
      {#if peer.selection.length}
        <div class="browse-queue row spread wrap">
          <div class="selection-count"><strong>{peer.selection.length} selected</strong><small>{bytes(selectedBytes)}</small></div>
          <div class="row wrap">
            <label class="check-label"><input type="checkbox" bind:checked={peer.selectedOnly} onchange={() => peer.page = 0} /> Selected only</label>
            <button class="icon-button" aria-label="Clear selection" title="Clear selection" onclick={() => { peer.selection = []; peer.selectedOnly = false }}><Icon name="close" size={16} /></button>
            <button class="primary" disabled={peer.loading || peer.queueing || !destination} onclick={() => queue(peer, peer.selection)}><Icon name="Transfers" size={16} />Queue {peer.selection.length} {peer.selection.length === 1 ? 'file' : 'files'}</button>
          </div>
        </div>
      {/if}
    </section>
  {:else}
    <div class="empty chat-empty"><span class="empty-icon"><Icon name="Browse" size={24} /></span><p>Enter a Soulseek username or open a peer from Search.</p></div>
  {/if}
</div>

{#if historyOpen}
  <div class="browse-modal-backdrop" role="presentation" onclick={(event) => { if (event.target === event.currentTarget) historyOpen = false }}>
    <div class="browse-modal" role="dialog" aria-modal="true" aria-label="Browse history">
      <header class="row spread">
        <h2>Browse history</h2>
        <button type="button" class="icon-button" aria-label="Close history" onclick={() => historyOpen = false}><Icon name="close" size={16} /></button>
      </header>
      {#if history.length}
        <ul class="browse-history-list scroller">
          {#each history as entry (entry.peer + entry.accessedAt)}
            <li class="row spread wrap">
              <button type="button" class="text-button browse-history-peer" onclick={() => { open(entry.peer); historyOpen = false }}>{entry.peer}</button>
              <div class="row">
                <small>{dates.format(Date.parse(entry.accessedAt))}</small>
                <button type="button" class="icon-button" aria-label={'Remove ' + entry.peer + ' from history'} title="Remove from history" onclick={() => removeHistory(entry.peer)}><Icon name="close" size={14} /></button>
              </div>
            </li>
          {/each}
        </ul>
      {:else}
        <p class="muted">No peers in history yet.</p>
      {/if}
    </div>
  </div>
{/if}

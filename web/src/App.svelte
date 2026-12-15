<script lang="ts">
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import Settings from './Settings.svelte'
  import Transfers from './Transfers.svelte'
  import SearchResults from './SearchResults.svelte'
  import Chat from './Chat.svelte'
  import ShareFolders from './ShareFolders.svelte'
  import { api, setCSRF, RequestError, bytes } from './model'
  import type { Status, ShareView, Snapshot, Job } from './model'

  type Section = 'Search' | 'Transfers' | 'Shares' | 'Chat' | 'Settings'
  const sections: Section[] = ['Search', 'Transfers', 'Shares', 'Chat', 'Settings']
  let section = $state<Section>('Search')
  let auth = $state<'loading' | 'login' | 'setup' | 'ready'>('loading')
  let loginUser = $state('')
  let loginPassword = $state('')
  let bootstrapKey = $state('')
  let busy = $state(false)
  let error = $state('')
  let toast = $state<{ text: string; job?: string }>()
  let toastTimer: ReturnType<typeof setTimeout>
  let status = $state<Status>()
  let shares = $state<ShareView>()
  let notices = $state<Snapshot>()
  let notifications = $state(false)
  let stream: EventSource | undefined
  let refreshTimer: ReturnType<typeof setTimeout>
  let revision = $state(0)
  let chatRevision = $state(0)
  let chatRefreshTimer: ReturnType<typeof setTimeout>
  let updates = $state<{ type: string; data: unknown }>()
  let selectedJob = $state('')
  let settingsPage = $state('')
  let prefill = $state('')
  let online = $derived(status?.session.state === 'connected' || status?.session.state === 'demo')

  function showError(e: unknown) { error = e instanceof Error ? e.message : 'Something went wrong.' }
  function notify(text: string, job?: string) {
    toast = { text, job }; clearTimeout(toastTimer)
    toastTimer = setTimeout(() => toast = undefined, 7000)
  }
  function route() {
    const [tab, id] = location.hash.slice(1).split('/')
    const next = sections.find(s => s.toLowerCase() === tab) || 'Search'
    if (next === 'Settings' && (next !== section || settingsPage !== (id || ''))) window.scrollTo(0, 0)
    section = next
    selectedJob = section === 'Transfers' ? id || '' : ''
    settingsPage = section === 'Settings' ? id || '' : ''
    if (auth === 'ready' && section === 'Shares') void loadShares()
  }
  function find(value: string) { prefill = value; location.hash = 'search' }
  onMount(() => {
    route(); window.addEventListener('hashchange', route); void init()
    return () => {
      window.removeEventListener('hashchange', route)
      stream?.close(); clearTimeout(refreshTimer); clearTimeout(chatRefreshTimer); clearTimeout(toastTimer)
    }
  })
  async function init() {
    stream?.close()
    try {
      const s = await api<{ authenticated: boolean; required: boolean; bootstrap: boolean; csrf_token: string }>('/session')
      if (s.authenticated) { setCSRF(s.csrf_token); await enter() }
      else if (!s.required) await signIn()
      else auth = s.bootstrap ? 'setup' : 'login'
    } catch (e) { auth = 'login'; showError(e) }
  }
  async function signIn() {
    busy = true; error = ''
    try {
      if (auth === 'setup') await api('/access', 'PUT', { required: true, username: loginUser, password: loginPassword }, { Authorization: 'Bearer ' + bootstrapKey })
      const s = await api<{ csrf_token: string }>('/session', 'POST', { username: loginUser, password: loginPassword })
      setCSRF(s.csrf_token); loginPassword = ''; bootstrapKey = ''
      await enter()
    } catch (e) { if (auth === 'loading') auth = 'login'; showError(e) }
    finally { busy = false }
  }
  async function enter() {
    auth = 'ready'
    await refreshStatus()
    if (section === 'Shares') await loadShares()
    stream?.close()
    const events = new EventSource('/api/v1/events')
    stream = events
    const refresh = () => {
      clearTimeout(refreshTimer)
      refreshTimer = setTimeout(() => {
        revision++; void refreshStatus()
        if (section === 'Shares') void loadShares()
      }, 200)
    }
    for (const event of ['session.changed', 'transfer.updated', 'transfer.completed', 'transfer.failed', 'transfer.policy_changed', 'share.scan_completed', 'reset', 'diagnostics.completed']) events.addEventListener(event, refresh)
    const refreshChat = () => {
      clearTimeout(chatRefreshTimer)
      chatRefreshTimer = setTimeout(() => chatRevision++, 120)
    }
    events.addEventListener('chat.updated', refreshChat)
    events.addEventListener('reset', refreshChat)
    events.onopen = () => { refresh(); refreshChat(); updates = {type: 'reset', data: null} }
    events.onerror = () => void refreshStatus()
    for (const event of ['search.results', 'search.finished']) {
      events.addEventListener(event, (e: MessageEvent) => updates = { type: event, data: JSON.parse(e.data).payload })
    }
  }
  async function refreshStatus() {
    try { status = await api<Status>('/status') }
    catch (e) {
      if (e instanceof RequestError && e.status === 401) { auth = 'loading'; void init() }
    }
  }
  async function loadShares() {
    try { shares = await api('/shares') } catch (e) { showError(e) }
  }
  async function rescan() {
    try { await api('/shares/rescan', 'POST'); await loadShares() } catch (e) { showError(e) }
  }
  async function showNotices() {
    notifications = !notifications
    if (notifications) {
      try { notices = await api('/diagnostics') } catch (e) { showError(e) }
    }
  }
  async function refreshAccess() { auth = 'loading'; setCSRF(''); await init() }
  async function viewJob(j: Job) { location.hash = 'transfers/' + j.id }
</script>

{#if auth !== 'ready'}
  <main class="gate">
    <section class="gate-card">
      <div class="brand"><span class="brand-icon"><Icon name="mark" /></span>Soulseekarr</div>
      {#if auth === 'loading'}<p class="muted">Opening Soulseekarr…</p>
      {:else}
        <h1>{auth === 'setup' ? 'Set up access' : 'Sign in'}</h1>
        <form class="stack" onsubmit={(e) => { e.preventDefault(); void signIn() }}>
          {#if auth === 'setup'}<label>Deployment API key <input type="password" bind:value={bootstrapKey} required /></label>{/if}
          <label>Username <input autocomplete="username" bind:value={loginUser} required /></label>
          <label>Password <input type="password" autocomplete={auth === 'setup' ? 'new-password' : 'current-password'} minlength={auth === 'setup' ? 12 : undefined} bind:value={loginPassword} required /></label>
          {#if error}<p class="alert" role="alert">{error}</p>{/if}
          <button class="primary" disabled={busy}>{auth === 'setup' ? 'Create operator' : 'Sign in'}</button>
        </form>
      {/if}
    </section>
  </main>
{:else}
  <div class="shell">
    <aside class="sidebar">
      <a class="brand" href="#search"><span class="brand-icon"><Icon name="mark" /></span>Soulseekarr</a>
      <nav aria-label="Main navigation">
        {#each sections as item}
          <a class:current={section === item} href={'#' + item.toLowerCase()} aria-current={section === item ? 'page' : undefined}><Icon name={item} /><span>{item}</span></a>
        {/each}
      </nav>
      <a href="#settings" class="connection"><span class:online class="dot"></span>{status?.session.state === 'demo' ? 'Demo mode' : online ? 'Connected' : status?.session.state === 'not_configured' ? 'Setup required' : 'Soulseek offline'}</a>
    </aside>
    <main class="workspace">
      <header class="top">
        <h1>{section}</h1>
        <div class="row">
          {#if status?.session.state === 'demo' && section !== 'Settings'}<a class="mode-label" href="#settings">Demo mode</a>{/if}
          {#if section === 'Transfers' && status?.transfers.bytes_per_second}<span class="rate">↓ {bytes(status.transfers.bytes_per_second)}/s</span>{/if}
          <button class="icon-button" aria-label="Notifications" class:unread={Boolean(status?.transfers.needs_attention)} onclick={showNotices}><Icon name="bell" /></button>
        </div>
      </header>
      {#if notifications}
        <section class="popover notice" aria-label="Notifications">
          <div class="row spread"><h2>Notifications</h2><button class="icon-button" aria-label="Close notifications" onclick={() => notifications = false}><Icon name="close" /></button></div>
          {#each notices?.recent_issues || [] as issue}
            <a class="notice-link" href={'#transfers/' + issue.transfer_id} onclick={() => notifications = false}>{issue.message}</a>
          {:else}<p class="muted">No transfers need attention.</p>{/each}
        </section>
      {/if}
      {#if error}<div class="alert row spread" role="alert"><span>{error}</span><button class="icon-button" aria-label="Dismiss error" onclick={() => error = ''}><Icon name="close" size={15} /></button></div>{/if}
      <div hidden={section !== 'Search'} class="search-section">
        <SearchResults {status} {online} {updates} {prefill} onPrefill={() => prefill = ''} {notify} {showError} />
      </div>
      {#if section === 'Transfers'}
        {#if status?.transfer_window?.scheduled && !status.transfer_window.allowed}
          <div class="panel schedule-notice row spread wrap"><span><strong>Paused by weekly schedule</strong> <small>Queued downloads wait for an allowed hour.</small></span><a href="#settings/schedule">Edit schedule</a></div>
        {/if}
        <Transfers {selectedJob} {revision} {showError} {notify} {find} open={viewJob} />
      {:else if section === 'Shares'}
        <div class="stack share-page">
          <ShareFolders view={shares} demo={status?.session.state === 'demo'} {notify} {showError} onSaved={loadShares} />
          {#if shares?.scanning || shares?.roots.length}
            <div class="toolbar"><p class="muted">{shares.uploads} active uploads</p><button onclick={rescan} disabled={shares.scanning}><Icon name="refresh" size={18} />{shares.scanning ? 'Scanning…' : 'Rescan shares'}</button></div>
          {/if}
          {#if shares?.preview.length}
            <section class="panel settings-card"><h2>Visible files</h2><ul class="file-list">{#each shares.preview as f (f.path)}<li><Icon name="file" size={16} /><div><strong>{f.path}</strong><small>{bytes(f.size)}</small></div></li>{/each}</ul></section>
          {/if}
        </div>
      {:else if section === 'Chat'}
        <Chat {status} revision={chatRevision} {showError} />
      {:else if section === 'Settings'}
        <Settings page={settingsPage} {status} {notify} {showError} onAccess={refreshAccess} />
      {/if}
      {#if toast}
        <div class="toast row" role="status"><span class="positive"><Icon name="check" size={18} /></span><strong>{toast.text}</strong>{#if toast.job}<a href={'#transfers/' + toast.job} onclick={() => toast = undefined}>View transfer</a>{/if}<button class="icon-button" aria-label="Dismiss notification" onclick={() => toast = undefined}><Icon name="close" size={16} /></button></div>
      {/if}
    </main>
  </div>
{/if}

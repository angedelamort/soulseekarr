<script lang="ts">
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import TrafficSettings from './TrafficSettings.svelte'
  import { api, bytes, title } from './model'
  import type { Status, Snapshot, Access, Key, StorageSettings, SoulseekSettings } from './model'

  let { page, status, notify, showError, onAccess }: {page: string; status?: Status; notify: (text: string) => void; showError: (e: unknown) => void; onAccess: () => void} = $props()
  const tabs = [
    { id: 'general', label: 'General' },
    { id: 'transfers', label: 'Transfers' },
    { id: 'schedule', label: 'Schedule' },
    { id: 'access', label: 'Access' },
    { id: 'api-keys', label: 'API keys' },
    { id: 'lidarr', label: 'Lidarr' },
    { id: 'diagnostics', label: 'Diagnostics' },
  ] as const
  let selected = $derived(tabs.find(tab => tab.id === page)?.id || 'general')
  type Lidarr = { url: string; key_saved: boolean; version?: string }
  let diagnostics = $state<Snapshot>()
  let storage = $state<StorageSettings>()
  let soulseek = $state<SoulseekSettings>()
  let soulseekUser = $state('')
  let soulseekPassword = $state('')
  let connectingSoulseek = $state(false)
  let downloadFolder = $state('')
  let incompleteFolder = $state('')
  let savingFolder = $state(false)
  let checking = $state(false)
  let access = $state<Access>()
  let keys = $state<Key[]>([])
  let requireLogin = $state(true)
  let operator = $state('')
  let password = $state('')
  let keyName = $state('')
  let keyScope = $state('diagnostics')
  let newKey = $state('')
  let keyField = $state<HTMLInputElement>()
  let creatingKey = $state(false)
  let lidarr = $state<Lidarr>()
  let lidarrDraft = $state({ url: '', api_key: '' })
  let lidarrProbe = $state<Lidarr>()
  let lidarrAction = $state<'test' | 'save' | 'remove'>()
  let lidarrInfo = $derived(lidarrProbe ?? lidarr)
  let lidarrURL = $derived(lidarrDraft.url.trim().replace(/\/+$/, ''))
  let canReuseLidarrKey = $derived(!!lidarr?.key_saved && lidarrURL === lidarr.url)
  let connectionChanged = $derived(!!lidarr && (lidarrURL !== lidarr.url || !!lidarrDraft.api_key))
  type Bridge = {
    enabled: boolean
    setup_artist: string
    setup_album: string
    newznab: { url: string; api_path: string; api_key: string; categories: string }
    sabnzbd: { host: string; port: number; url_base: string; api_key: string; category: string }
  }
  let bridge = $state<Bridge>()
  let bridgeDraft = $state({ enabled: false, setup_artist: '', setup_album: '' })
  let bridgeChanged = $derived(!!bridge && (bridgeDraft.enabled !== bridge.enabled ||
    bridgeDraft.setup_artist !== bridge.setup_artist || bridgeDraft.setup_album !== bridge.setup_album))
  const permissions: Record<string, string> = {
    operator: 'Operator', diagnostics: 'Diagnostics only', mcp_read: 'MCP read', mcp_write: 'MCP read and write',
  }
  const keyHelp: Record<string, string> = {
    operator: 'Full REST access, including settings, downloads and API keys.',
    diagnostics: 'Read service health and run setup checks.',
    mcp_read: 'Read search results, transfer status and service information via MCP.',
    mcp_write: 'Run MCP read tools and use enabled mutation tools.',
  }
  const connectionLabels: Record<string, string> = {
    connected: 'Connected to Soulseek', demo: 'Demo mode', not_configured: 'Account setup needed',
    connecting: 'Connecting to Soulseek', login_rejected: 'Soulseek rejected the sign-in',
    signed_in_elsewhere: 'Soulseek account in use elsewhere', offline: 'Soulseek offline',
  }
  async function load() {
    try {
      await Promise.all([
        api<StorageSettings>('/settings/storage').then(value => { storage = value; downloadFolder = value.download_folder; incompleteFolder = value.incomplete_folder }),
        api<SoulseekSettings>('/settings/soulseek').then(setSoulseek),
        api<Access>('/access').then(value => { access = value; requireLogin = value.required; operator = value.username }),
        api<Key[]>('/api-keys').then(value => { keys = value }),
        api<Lidarr & { bridge?: Bridge }>('/integrations/lidarr').then(value => {
          setLidarr(value)
          if (value.bridge) setBridge(value.bridge)
        }),
        refreshChecks(),
      ])
    } catch (e) { showError(e) }
  }
  onMount(() => { void load() })
  async function refreshChecks() { diagnostics = await api<Snapshot>('/diagnostics') }
  let lastDiagnosticsKey = ''
  $effect(() => {
    if (selected !== 'diagnostics') { lastDiagnosticsKey = ''; return }
    const session = status?.session
    const key = [session?.state, session?.last_success_at, session?.port, session?.distributed, !!session?.last_share_search_at].join('|')
    if (key === lastDiagnosticsKey || checking) return
    lastDiagnosticsKey = key
    void refreshChecks().catch(showError)
  })
  function setSoulseek(value: SoulseekSettings) {
    soulseek = value
    soulseekUser = value.username
    soulseekPassword = ''
  }
  let soulseekState = $derived(soulseek?.state || status?.session.state || '')
  let soulseekDemo = $derived(status?.session.state === 'demo' || soulseek?.state === 'demo')
  $effect(() => {
    const state = status?.session.state
    if (!state || !soulseek || connectingSoulseek || soulseekDemo || state === soulseek.state) return
    void api<SoulseekSettings>('/settings/soulseek').then(value => { soulseek = value }).catch(() => {})
  })
  let canReuseSoulseekPassword = $derived(!!soulseek?.password_saved && soulseekUser.trim() === soulseek.username)
  async function connectSoulseek() {
    connectingSoulseek = true
    try {
      setSoulseek(await api<SoulseekSettings>('/settings/soulseek', 'PUT', {
        username: soulseekUser.trim(),
        password: soulseekPassword,
      }))
      notify(soulseek?.state === 'connected' ? 'Connected to Soulseek' : 'Soulseek connection saved')
      await refreshChecks()
    } catch (e) { showError(e) }
    finally { connectingSoulseek = false }
  }
  async function disconnectSoulseek() {
    connectingSoulseek = true
    try {
      await api('/settings/soulseek', 'DELETE')
      setSoulseek({ username: '', password_saved: false, state: 'not_configured' })
      notify('Soulseek disconnected')
      await refreshChecks()
    } catch (e) { showError(e) }
    finally { connectingSoulseek = false }
  }
  async function saveFolder() {
    savingFolder = true
    try {
      const saved = await api<StorageSettings>('/settings/storage', 'PUT', {
        download_folder: downloadFolder.trim(),
        incomplete_folder: incompleteFolder.trim(),
      })
      storage = saved
      downloadFolder = saved.download_folder
      incompleteFolder = saved.incomplete_folder
      notify('Download folders saved')
      await refreshChecks()
    } catch (e) { showError(e) }
    finally { savingFolder = false }
  }
  async function runChecks() {
    checking = true
    try {
      const check = await api<{id: string}>('/diagnostics/checks', 'POST')
      for (let i = 0; i < 100; i++) {
        const run = await api<{status: string; result: Snapshot}>('/diagnostics/checks/' + check.id)
        if (run.status === 'completed') { diagnostics = run.result; return }
        await new Promise(resolve => setTimeout(resolve, 300))
      }
      throw new Error('The checks are still running. Open Diagnostics again to see the results.')
    } catch (e) { showError(e) }
    finally { checking = false }
  }
  async function updateAccess() {
    try { await api('/access', 'PUT', { required: requireLogin, username: operator, password }); password = ''; onAccess() }
    catch (e) { showError(e) }
  }
  async function signOut() {
    try { await api('/session', 'DELETE'); onAccess() }
    catch (e) { showError(e) }
  }
  async function createKey() {
    creatingKey = true
    try {
      const k = await api<Key>('/api-keys', 'POST', { name: keyName.trim(), scope: keyScope })
      newKey = k.key || ''; keyName = ''; keys = [k, ...keys]
    } catch (e) { showError(e) }
    finally { creatingKey = false }
  }
  async function copyKey() {
    try {
      await navigator.clipboard.writeText(newKey)
      notify('Key copied')
    } catch {
      keyField?.focus()
      keyField?.select()
      notify('Key selected. Copy it from the field.')
    }
  }
  async function revoke(k: Key) {
    try { await api('/api-keys/' + k.id, 'DELETE'); keys = keys.filter(x => x.id !== k.id) }
    catch (e) { showError(e) }
  }
  function setLidarr(value: Lidarr) {
    lidarr = value
    lidarrDraft = { url: value.url, api_key: '' }
    lidarrProbe = undefined
  }
  async function testLidarr() {
    lidarrAction = 'test'
    lidarrProbe = undefined
    try {
      lidarrProbe = await api<Lidarr>('/integrations/lidarr/test', 'POST', lidarrDraft)
      notify('Connected to Lidarr ' + lidarrProbe.version)
    } catch (e) { showError(e) }
    finally { lidarrAction = undefined }
  }
  function setBridge(value: Bridge) {
    bridge = value
    bridgeDraft = {
      enabled: value.enabled,
      setup_artist: value.setup_artist,
      setup_album: value.setup_album,
    }
  }
  async function saveLidarrSettings() {
    if (lidarrAction || (!connectionChanged && !bridgeChanged)) return
    lidarrAction = 'save'
    let connectionSaved = false
    try {
      if (connectionChanged) {
        setLidarr(await api<Lidarr>('/integrations/lidarr', 'PUT', lidarrDraft))
        connectionSaved = true
      }
      if (bridgeChanged) setBridge(await api<Bridge>('/integrations/lidarr/bridge', 'PUT', bridgeDraft))
      notify('Lidarr settings saved')
    } catch (e) {
      if (connectionSaved) notify('Lidarr connection saved')
      showError(e)
    } finally { lidarrAction = undefined }
  }
  async function copyBridge(value: string, name: string, field: Element | null) {
    try {
      await navigator.clipboard.writeText(value)
      notify(name + ' copied')
    } catch {
      const selection = window.getSelection()
      if (!field || !selection) return
      const range = document.createRange()
      range.selectNodeContents(field)
      selection.removeAllRanges()
      selection.addRange(range)
      notify(name + ' selected. Copy it from the page.')
    }
  }
  async function removeLidarr() {
    lidarrAction = 'remove'
    try {
      await api('/integrations/lidarr', 'DELETE')
      setLidarr({ url: '', key_saved: false })
      notify('Lidarr connection removed')
    } catch (e) { showError(e) }
    finally { lidarrAction = undefined }
  }
</script>
<div class="settings-page">
  <nav class="settings-nav" aria-label="Settings categories">
    {#each tabs as tab (tab.id)}
      <a href={tab.id === 'general' ? '#settings' : '#settings/' + tab.id} aria-current={selected === tab.id ? 'page' : undefined}>{tab.label}</a>
    {/each}
  </nav>

  <div class="settings-content">
    <TrafficSettings page={selected === 'transfers' || selected === 'schedule' ? selected : undefined} current={status?.transfer_window} {notify} {showError} />

    {#if selected === 'general'}
      <section class="settings-view" aria-labelledby="settings-general">
        <header class="settings-intro"><h2 id="settings-general">General</h2><p class="muted">Soulseek connection and storage.</p></header>
        <div class="settings-field" aria-label="Soulseek connection">
          <strong>Soulseek connection</strong>
          <div class="settings-value">
            <strong class:positive={soulseekState === 'connected'}>{soulseekState ? connectionLabels[soulseekState] || title(soulseekState) : 'Loading connection…'}</strong>
            {#if soulseekDemo}
              <p class="muted">Search, browse, downloads and chat use local samples. Live peers and uploads need a Soulseek connection.</p>
              <p class="muted">Start Soulseekarr without demo mode, then connect the account here.</p>
            {:else if soulseekState === 'not_configured'}
              <p class="muted">Enter the Soulseek username and password, then connect.</p>
            {:else if soulseek?.username || status?.session.username}
              <p class="muted">{soulseek?.username || status?.session.username}{(soulseek?.port || status?.session.port) ? ' · Peer port ' + (soulseek?.port || status?.session.port) : ''}</p>
            {/if}
          </div>
        </div>
        {#if soulseek && !soulseekDemo}
          <form class="settings-form" onsubmit={(e) => { e.preventDefault(); void connectSoulseek() }}>
            <label class="settings-field"><span>Soulseek username</span><input bind:value={soulseekUser} autocomplete="username" maxlength="64" required disabled={connectingSoulseek} /></label>
            <label class="settings-field"><span>Soulseek password</span><input type="password" bind:value={soulseekPassword} placeholder={canReuseSoulseekPassword ? 'Password saved' : 'Enter password'} required={!canReuseSoulseekPassword} disabled={connectingSoulseek} autocomplete="current-password" /></label>
            <div class="settings-actions row wrap">
              <button class="primary" disabled={connectingSoulseek || !soulseekUser.trim() || (!soulseekPassword && !canReuseSoulseekPassword)}>{connectingSoulseek ? 'Connecting…' : 'Connect'}</button>
              {#if soulseek?.password_saved}<button type="button" disabled={connectingSoulseek} onclick={disconnectSoulseek}>Disconnect</button>{/if}
            </div>
          </form>
        {/if}
        {#if storage}
          <form class="settings-form" onsubmit={(e) => { e.preventDefault(); void saveFolder() }}>
            <div class="settings-field">
              <div class="settings-value">
                <label for="settings-download-folder">Completed downloads</label>
                <small id="download-folder-help">{#if storage.download_env}Set by <code>{storage.download_env}</code>.{:else}Soulseekarr creates this folder if needed. New transfers finish here.{/if}</small>
              </div>
              <input id="settings-download-folder" aria-describedby="download-folder-help" bind:value={downloadFolder} readonly={Boolean(storage.download_env)} required />
            </div>
            <div class="settings-field">
              <div class="settings-value">
                <label for="settings-incomplete-folder">Incomplete downloads</label>
                <small id="incomplete-folder-help">Soulseekarr creates this folder if needed. Partial files stay here until a transfer finishes.</small>
              </div>
              <input id="settings-incomplete-folder" aria-describedby="incomplete-folder-help" bind:value={incompleteFolder} required />
            </div>
            <div class="settings-field"><strong>Shared folders</strong><div class="row wrap"><span class="muted">{storage.share_folders.length} configured</span><a class="button" href="#shares">Manage shares</a></div></div>
            <div class="settings-actions"><button class="primary" disabled={savingFolder || !downloadFolder.trim() || !incompleteFolder.trim() || (downloadFolder.trim() === storage.download_folder && incompleteFolder.trim() === storage.incomplete_folder)}>Save download folders</button></div>
          </form>
        {:else}
          <p class="muted">Loading folder settings…</p>
        {/if}
      </section>
    {:else if selected === 'access'}
      <section class="settings-view" aria-labelledby="settings-access">
        <header class="settings-intro row spread wrap"><div><h2 id="settings-access">Access</h2><p class="muted">Manage web sign-in.</p></div>{#if access?.required}<button onclick={signOut}>Sign out</button>{/if}</header>
        {#if access}
          <form class="settings-form" onsubmit={(e) => { e.preventDefault(); void updateAccess() }}>
            <div class="settings-field settings-toggle">
              <div class="settings-value"><label for="settings-login">Require sign-in</label>{#if !requireLogin}<small id="settings-login-help">Anyone who can reach the web interface can operate it in this mode.</small>{/if}</div>
              <input id="settings-login" type="checkbox" bind:checked={requireLogin} aria-describedby={requireLogin ? undefined : 'settings-login-help'} />
            </div>
            {#if requireLogin}
              <label class="settings-field"><span>Operator username</span><input bind:value={operator} autocomplete="username" /></label>
              <label class="settings-field"><span>Password</span><input type="password" minlength="12" placeholder={access.username ? 'Keep current password' : 'At least 12 characters'} bind:value={password} autocomplete="new-password" /></label>
            {/if}
            <div class="settings-actions"><button class="primary">Save access settings</button></div>
          </form>
        {:else}<p class="muted">Loading access settings…</p>{/if}
      </section>
    {:else if selected === 'api-keys'}
      <section class="settings-view" aria-labelledby="settings-keys">
        <header class="settings-intro"><h2 id="settings-keys">API keys</h2><p class="muted">Create a key for remote configuration, diagnostics or automation.</p></header>
        <form class="settings-form" onsubmit={(e) => { e.preventDefault(); void createKey() }}>
          <label class="settings-field"><span>API key name</span><input bind:value={keyName} placeholder="e.g. Home server" required maxlength="64" /></label>
          <div class="settings-field">
            <div class="settings-value"><label for="settings-key-permissions">Permissions</label><small id="settings-key-help">{keyHelp[keyScope]}</small></div>
            <select id="settings-key-permissions" aria-describedby="settings-key-help" bind:value={keyScope}>
              <option value="diagnostics">Diagnostics only</option><option value="operator">Operator</option>
              {#if status?.capabilities.includes('mcp')}<option value="mcp_read">MCP read</option><option value="mcp_write">MCP read and write</option>{/if}
            </select>
          </div>
          <div class="settings-actions"><button class="primary" disabled={creatingKey || !keyName.trim()}>Create key</button></div>
        </form>
        {#if newKey}
          <div class="key-box stack"><label>Copy this key now. It’s shown once.<input aria-label="New API key" bind:this={keyField} value={newKey} readonly spellcheck="false" /></label><div class="row wrap"><button onclick={copyKey}>Copy key</button><button onclick={() => newKey = ''}>Done</button></div></div>
        {/if}
        {#if keys.length}<ul class="settings-list">{#each keys as k (k.id)}<li class="row spread wrap"><span class="path">{k.name}<small>{permissions[k.scope] || title(k.scope)}</small></span><button aria-label={'Revoke ' + k.name} onclick={() => revoke(k)}>Revoke</button></li>{/each}</ul>{/if}
      </section>
    {:else if selected === 'lidarr'}
      <section class="settings-view" aria-labelledby="settings-lidarr">
        <header class="settings-intro">
          <h2 id="settings-lidarr">Lidarr</h2>
          <p class="muted">Let Lidarr search Soulseek and send downloads to Soulseekarr.</p>
        </header>
        {#if lidarr}
          <form class="settings-form" onsubmit={(e) => { e.preventDefault(); void saveLidarrSettings() }}>
            <section class="settings-form" aria-labelledby="lidarr-connection">
              <div>
                <h3 id="lidarr-connection">Connect to Lidarr (optional)</h3>
                <p class="muted">Check album track lists before a grab.</p>
              </div>
              <label class="settings-field">
                <span>Lidarr URL</span>
                <input type="url" placeholder="http://lidarr:8686" bind:value={lidarrDraft.url} required={connectionChanged}
                  disabled={!!lidarrAction} oninput={() => { lidarrProbe = undefined }} />
              </label>
              <label class="settings-field">
                <span>Lidarr API key</span>
                <input type="password" bind:value={lidarrDraft.api_key} placeholder={canReuseLidarrKey ? 'Key saved' : 'Enter API key'}
                  required={connectionChanged && !canReuseLidarrKey} disabled={!!lidarrAction} oninput={() => { lidarrProbe = undefined }} autocomplete="off" />
              </label>
              <div class="row wrap">
                <button type="button" disabled={!!lidarrAction || !lidarrURL} onclick={testLidarr}>{lidarrAction === 'test' ? 'Testing…' : 'Test connection'}</button>
                {#if lidarr.key_saved}<button type="button" disabled={!!lidarrAction} onclick={removeLidarr}>Remove connection</button>{/if}
              </div>
              {#if lidarrInfo?.version}<p class="positive">Connected · Lidarr {lidarrInfo.version}</p>{:else if lidarr.key_saved}<p class="positive">Connection saved</p>{/if}
            </section>
            {#if bridge}
              <section class="settings-form lidarr-bridge-settings" aria-label="Lidarr bridge">
                {#snippet bridgeField(label: string, value: string, copyName?: string)}
                  <div class="bridge-row">
                    <dt>{label}</dt>
                    <dd><code>{value}</code>{#if copyName}<button type="button" aria-label={'Copy ' + copyName} onclick={(e) => copyBridge(value, copyName, e.currentTarget.previousElementSibling)}>Copy</button>{/if}</dd>
                  </div>
                {/snippet}
                <label class="check-label"><input type="checkbox" bind:checked={bridgeDraft.enabled} disabled={!!lidarrAction} /> Enable Lidarr bridge</label>
                {#if bridgeDraft.enabled}
                  <p class="muted">In Lidarr, turn on <strong>Show Advanced</strong> and add the download client first. Copy the generated API key from each card into its matching Lidarr entry.</p>
                  {#if !bridge.newznab.url}
                    <p class="muted">Replace <code>{'<host-here>'}</code> with the Soulseekarr hostname or IP address reachable from Lidarr. Adjust the port and protocol to match your setup.</p>
                  {/if}
                  <div class="bridge-grid">
                    <section class="bridge-card" aria-labelledby="bridge-sabnzbd">
                      <h3 id="bridge-sabnzbd">SABnzbd download client</h3>
                      <p class="muted">Settings → Download Clients → Add → SABnzbd</p>
                      <dl>
                        {@render bridgeField('Host', bridge.sabnzbd.host || '<host-here>', bridge.sabnzbd.host ? 'SABnzbd host' : undefined)}
                        {@render bridgeField('Port', String(bridge.sabnzbd.port || 8842))}
                        {@render bridgeField('Use SSL', bridge.newznab.url ? (bridge.newznab.url.startsWith('https:') ? 'On' : 'Off') : 'On for HTTPS')}
                        {@render bridgeField('URL Base', bridge.sabnzbd.url_base, 'SABnzbd URL base')}
                        {@render bridgeField('API Key', bridge.sabnzbd.api_key, 'SABnzbd API key')}
                        {@render bridgeField('Category', bridge.sabnzbd.category, 'SABnzbd category')}
                      </dl>
                      <p class="muted">Click <strong>Test</strong>, then <strong>Save</strong>.</p>
                    </section>
                    <section class="bridge-card" aria-labelledby="bridge-newznab">
                      <h3 id="bridge-newznab">Newznab indexer</h3>
                      <p class="muted">Settings → Indexers → Add → Newznab</p>
                      <dl>
                        {@render bridgeField('URL', bridge.newznab.url || 'http://<host-here>:8842', bridge.newznab.url ? 'Newznab URL' : undefined)}
                        {@render bridgeField('API Path', bridge.newznab.api_path, 'Newznab API path')}
                        {@render bridgeField('API Key', bridge.newznab.api_key, 'Newznab API key')}
                        {@render bridgeField('Categories', bridge.newznab.categories)}
                        {@render bridgeField('Download Client', 'The SABnzbd entry above')}
                        {@render bridgeField('Interactive Search', 'On')}
                        {@render bridgeField('RSS', 'Off')}
                      </dl>
                      <p class="muted">For a fresh indexer, save a test album below before clicking <strong>Test</strong> and <strong>Save</strong> in Lidarr.</p>
                    </section>
                  </div>
                  <p class="muted">Enable <strong>Completed Download Handling</strong> in Lidarr. Mount Soulseekarr’s completed-download folder in Lidarr at the same path, or add a <strong>Remote Path Mapping</strong> for the SABnzbd host when the paths differ.</p>
                  <div>
                    <h3>Newznab test album</h3>
                    <p id="bridge-album-help" class="muted">Lidarr needs at least one result to pass the indexer test. Pick an artist and album that Soulseek can find.</p>
                  </div>
                  <label class="settings-field"><span>Test artist</span><input bind:value={bridgeDraft.setup_artist} disabled={!!lidarrAction} aria-describedby="bridge-album-help" /></label>
                  <label class="settings-field"><span>Test album</span><input bind:value={bridgeDraft.setup_album} disabled={!!lidarrAction} aria-describedby="bridge-album-help" /></label>
                {/if}
              </section>
            {:else}
              <p class="muted">Bridge settings are unavailable.</p>
            {/if}
            <div class="settings-actions">
              <button type="submit" class="primary" disabled={!!lidarrAction || (!connectionChanged && !bridgeChanged)}>
                {lidarrAction === 'save' ? 'Saving…' : 'Save settings'}
              </button>
            </div>
          </form>
        {:else}
          <p class="muted">Loading Lidarr settings…</p>
        {/if}
      </section>
    {:else if selected === 'diagnostics'}
      <section class="settings-view" aria-labelledby="settings-diagnostics">
        <header class="settings-intro row spread wrap">
          <div><h2 id="settings-diagnostics">Diagnostics</h2><p class="muted">Storage, connection and share checks.</p></div>
          <button onclick={runChecks} disabled={checking}><Icon name="refresh" size={16} />{checking ? 'Checking…' : 'Run checks'}</button>
        </header>
        <ul class="checks">{#each diagnostics?.checks || [] as c (c.name)}
          <li><div><strong>{title(c.name)}</strong><small>{c.message}{c.free_bytes != null ? ' ' + bytes(c.free_bytes) + ' free.' : ''}</small>{#if c.action}<small>{c.action}</small>{/if}{#if c.name === 'share_discoverability' && c.last_success_at}<small>Latest search reply {new Date(c.last_success_at).toLocaleString()}</small>{:else if (c.name === 'peer_reachability' || c.name === 'share_publication') && c.checked_at}<small>Checked {new Date(c.checked_at).toLocaleString()}</small>{/if}</div><span class:positive={c.status === 'passed'} class:warning={c.status === 'warning' || c.status === 'failed'}>{title(c.status)}</span></li>
        {/each}</ul>
        {#if status}<small>Soulseekarr {status.version} · {bytes(status.heap_bytes)} heap</small>{/if}
      </section>
    {/if}
  </div>
</div>

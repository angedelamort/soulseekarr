<script lang="ts">
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import TrafficSettings from './TrafficSettings.svelte'
  import { api, bytes, title } from './model'
  import type { Status, Snapshot, Access, Key, StorageSettings } from './model'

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
  type Root = { id: number; path: string; name: string }
  type Lidarr = { url: string; download_path: string; library_root: string; key_saved: boolean; version?: string; roots?: Root[] }
  let diagnostics = $state<Snapshot>()
  let storage = $state<StorageSettings>()
  let downloadFolder = $state('')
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
  let lidarr = $state<Lidarr>({ url: '', download_path: '', library_root: '', key_saved: false })
  let lidarrKey = $state('')
  let lidarrBusy = $state(false)
  let lidarrLoaded = $state(false)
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
        api<StorageSettings>('/settings/storage').then(value => { storage = value; downloadFolder = value.download_folder }),
        api<Access>('/access').then(value => { access = value; requireLogin = value.required; operator = value.username }),
        api<Key[]>('/api-keys').then(value => { keys = value }),
        api<Lidarr>('/integrations/lidarr').then(value => { lidarr = value; lidarrLoaded = true }),
        refreshChecks(),
      ])
    } catch (e) { showError(e) }
  }
  onMount(() => { void load() })
  async function refreshChecks() { diagnostics = await api<Snapshot>('/diagnostics') }
  async function saveFolder() {
    savingFolder = true
    try {
      const saved = await api<StorageSettings>('/settings/download-folder', 'PUT', { download_folder: downloadFolder.trim() })
      storage = saved
      downloadFolder = saved.download_folder
      notify('Download folder saved')
      await refreshChecks()
    } catch (e) { showError(e) }
    finally { savingFolder = false }
  }
  async function runChecks() {
    checking = true
    try {
      const check = await api<{id: string}>('/diagnostics/checks', 'POST')
      for (let i = 0; i < 45; i++) {
        const run = await api<{status: string; result: Snapshot}>('/diagnostics/checks/' + check.id)
        if (run.status === 'completed') { diagnostics = run.result; break }
        await new Promise(resolve => setTimeout(resolve, 300))
      }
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
  async function connectLidarr(save: boolean) {
    lidarrBusy = true
    const body = {url: lidarr.url, api_key: lidarrKey, download_path: lidarr.download_path, library_root: lidarr.library_root}
    try {
      lidarr = await api<Lidarr>('/integrations/lidarr' + (save ? '' : '/test'), save ? 'PUT' : 'POST', body)
      if (save) lidarrKey = ''
      notify(save ? 'Lidarr connection saved' : 'Connected to Lidarr ' + lidarr.version)
    } catch (e) { showError(e) }
    finally { lidarrBusy = false }
  }
  async function removeLidarr() {
    try {
      await api('/integrations/lidarr', 'DELETE')
      lidarr = { url: '', download_path: '', library_root: '', key_saved: false }
      lidarrKey = ''
      notify('Lidarr connection removed')
    } catch (e) { showError(e) }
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
            <strong class:positive={status?.session.state === 'connected'}>{status ? connectionLabels[status.session.state] || title(status.session.state) : 'Loading connection…'}</strong>
            {#if status?.session.state === 'demo'}
              <p class="muted">Search, browse, downloads and chat use local samples. Live peers and uploads need a Soulseek connection.</p>
              <p class="muted">To go live, set <code>soulseek.username</code> and <code>SLSK_PASSWORD_FILE</code>, then start Soulseekarr with your config file.</p>
            {:else if status?.session.state === 'not_configured'}
              <p class="muted">Set <code>soulseek.username</code> and <code>SLSK_PASSWORD_FILE</code>, then restart Soulseekarr with your config file.</p>
            {:else if status?.session.username}
              <p class="muted">{status.session.username}{status.session.port ? ' · Peer port ' + status.session.port : ''}</p>
            {/if}
          </div>
        </div>
        {#if storage}
          <form class="settings-form" onsubmit={(e) => { e.preventDefault(); void saveFolder() }}>
            <div class="settings-field">
              <div class="settings-value">
                <label for="settings-download-folder">Completed downloads</label>
                <small id="download-folder-help">{#if storage.download_env}Set by <code>{storage.download_env}</code>.{:else}Choose an existing folder on the server for new transfers.{/if}</small>
              </div>
              <input id="settings-download-folder" aria-describedby="download-folder-help" bind:value={downloadFolder} readonly={Boolean(storage.download_env)} required />
            </div>
            <div class="settings-field"><strong>Incomplete downloads</strong><code>{storage.incomplete_folder}</code></div>
            <div class="settings-field"><strong>Shared folders</strong><div class="row wrap"><span class="muted">{storage.share_folders.length} configured</span><a class="button" href="#shares">Manage shares</a></div></div>
            {#if !storage.download_env}
              <div class="settings-actions"><button class="primary" disabled={savingFolder || !downloadFolder.trim() || downloadFolder.trim() === storage.download_folder}>Save download folder</button></div>
            {/if}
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
        <header class="settings-intro row spread wrap">
          <div><h2 id="settings-lidarr">Lidarr</h2><p class="muted">Import completed downloads from Transfers.</p></div>
          {#if lidarr.version}<span class="positive">Connected · Lidarr {lidarr.version}</span>{:else if lidarr.key_saved}<span class="positive">Connection saved</span>{/if}
        </header>
        {#if lidarrLoaded}
          <form class="settings-form" onsubmit={(e) => { e.preventDefault(); void connectLidarr(true) }}>
            <label class="settings-field"><span>Lidarr URL</span><input type="url" placeholder="http://lidarr:8686" bind:value={lidarr.url} required /></label>
            <label class="settings-field"><span>Lidarr API key</span><input type="password" bind:value={lidarrKey} placeholder={lidarr.key_saved ? 'Key saved' : 'Enter API key'} autocomplete="off" /></label>
            <label class="settings-field"><span>Download path in Lidarr</span><input bind:value={lidarr.download_path} placeholder={storage?.download_folder || '/downloads/complete'} /></label>
            {#if lidarr.roots?.length}<label class="settings-field"><span>Library root</span><select bind:value={lidarr.library_root}><option value="">Default Lidarr match</option>{#each lidarr.roots as r (r.id)}<option value={r.path}>{r.name || r.path}</option>{/each}</select></label>{/if}
            <div class="settings-actions row wrap"><button type="button" disabled={lidarrBusy || !lidarr.url} onclick={() => connectLidarr(false)}>Test connection</button><button class="primary" disabled={lidarrBusy}>Save connection</button>{#if lidarr.key_saved}<button type="button" disabled={lidarrBusy} onclick={removeLidarr}>Remove connection</button>{/if}</div>
          </form>
        {:else}<p class="muted">Loading Lidarr settings…</p>{/if}
        <div class="settings-field"><strong>Torznab</strong><p class="muted">Using a Soulseek Torznab indexer in Lidarr also requires a compatible download client.</p></div>
      </section>
    {:else if selected === 'diagnostics'}
      <section class="settings-view" aria-labelledby="settings-diagnostics">
        <header class="settings-intro row spread wrap">
          <div><h2 id="settings-diagnostics">Diagnostics</h2><p class="muted">Storage, connection and share checks.</p></div>
          <button onclick={runChecks} disabled={checking}><Icon name="refresh" size={16} />{checking ? 'Checking…' : 'Run checks'}</button>
        </header>
        <ul class="checks">{#each diagnostics?.checks || [] as c (c.name)}
          <li><div><strong>{title(c.name)}</strong><small>{c.message}{c.free_bytes != null ? ' ' + bytes(c.free_bytes) + ' free.' : ''}</small>{#if c.action}<small>{c.action}</small>{/if}</div><span class:positive={c.status === 'passed'} class:warning={c.status === 'warning' || c.status === 'failed'}>{title(c.status)}</span></li>
        {/each}</ul>
        {#if status}<small>Soulseekarr {status.version} · {bytes(status.heap_bytes)} heap</small>{/if}
      </section>
    {/if}
  </div>
</div>

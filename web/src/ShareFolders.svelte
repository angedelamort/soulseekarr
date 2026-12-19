<script lang="ts">
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import { api, title } from './model'
  import type { DirListing, ShareFolder, ShareView, StorageSettings } from './model'

  let { view, demo, notify, showError, onSaved }: {
    view?: ShareView; demo: boolean; notify: (text: string) => void; showError: (e: unknown) => void; onSaved: () => void;
  } = $props()
  let settings = $state<StorageSettings>()
  let folders = $state<(ShareFolder & { id: number })[]>([])
  let nextID = 0
  let saving = $state(false)
  let picking = $state<number>()
  let listing = $state<DirListing>()
  let listingBusy = $state(false)
  let changed = $derived(JSON.stringify(folders.map(({ name, path }) => ({ name, path }))) !== JSON.stringify(settings?.share_folders))
  let hasMusicShare = $derived(folders.some(folder => folder.path && settings?.download_folder && folder.path === settings.download_folder))

  function useSettings(value: StorageSettings) {
    settings = value
    folders = value.share_folders.map(folder => ({ ...folder, id: nextID++ }))
  }
  onMount(() => { void api<StorageSettings>('/settings/storage').then(useSettings).catch(showError) })

  async function save() {
    saving = true
    try {
      useSettings(await api<StorageSettings>('/settings/share-folders', 'PUT', {
        share_folders: folders.map(({ name, path }) => ({ name: name.trim(), path: path.trim() })),
      }))
      onSaved()
      notify('Shared folders saved')
    } catch (e) { showError(e) }
    finally { saving = false }
  }
  function addFolder() {
    folders = [...folders, { name: '', path: '', id: nextID++ }]
  }
  function useDownloadFolder() {
    if (!settings?.download_folder) return
    const existing = folders.find(folder => folder.path === settings!.download_folder)
    if (existing) {
      if (!existing.name.trim()) existing.name = 'Music'
      return
    }
    folders = [...folders, { name: 'Music', path: settings.download_folder, id: nextID++ }]
  }
  async function openPicker(id: number, path = '') {
    picking = id
    listingBusy = true
    try {
      listing = await api<DirListing>('/filesystem' + (path ? '?path=' + encodeURIComponent(path) : ''))
    } catch (e) {
      showError(e)
      picking = undefined
      listing = undefined
    } finally { listingBusy = false }
  }
  function choosePath(path: string) {
    folders = folders.map(folder => folder.id === picking ? { ...folder, path, name: folder.name || title(path.split(/[\\/]/).filter(Boolean).at(-1) || 'Music') } : folder)
    picking = undefined
    listing = undefined
  }
</script>

<section class="panel settings-card stack share-settings">
  <div>
    <h2>Shared folders</h2>
    <p class="muted">{demo ? 'Folders are indexed locally in demo mode. Live uploads need a Soulseek connection.' : 'Soulseek peers can browse files here by share name. Choose folders on the Soulseekarr server.'}</p>
  </div>
  {#if settings}
    {#if !settings.share_folders.length && !settings.shares_env}
      <p class="alert setup-banner" role="status">Share at least one folder before peers can download from you. The completed downloads folder is a good first share.</p>
    {/if}
    {#if settings.shares_env}<p class="muted">Set by the <code>{settings.shares_env}</code> environment variable.</p>{/if}
    <form class="stack" onsubmit={(e) => { e.preventDefault(); void save() }}>
      {#each folders as folder, i (folder.id)}
        {@const scan = view?.roots.find(root => root.name === folder.name)}
        <div class="share-edit">
          <label>Share name<input bind:value={folder.name} readonly={Boolean(settings.shares_env)} required maxlength="96" /></label>
          <div class="share-path-row">
            <label>Folder path<input bind:value={folder.path} readonly={Boolean(settings.shares_env)} required /></label>
            {#if !settings.shares_env}
              <button type="button" onclick={() => openPicker(folder.id, folder.path)}>Browse…</button>
            {/if}
          </div>
          {#if !settings.shares_env}<button type="button" aria-label={'Remove ' + (folder.name || 'folder ' + (i + 1))} onclick={() => folders = folders.filter(x => x.id !== folder.id)}>Remove</button>{/if}
          {#if scan}<small class="share-scan" class:positive={scan.status === 'ready'}>{scan.error || (scan.status === 'ready' ? scan.file_count + ' files indexed' : title(scan.status))}</small>{/if}
        </div>
      {:else}
        <p class="muted">No folders shared yet.</p>
      {/each}
      {#if !settings.shares_env}
        <div class="row wrap">
          <button type="button" disabled={folders.length >= 32 || saving} onclick={addFolder}><Icon name="plus" size={16} />Add folder</button>
          {#if settings.download_folder && !hasMusicShare}
            <button type="button" disabled={folders.length >= 32 || saving} onclick={useDownloadFolder}>Use completed downloads</button>
          {/if}
          <button class="primary" disabled={!changed || saving || !folders.length}>Save shared folders</button>
        </div>
        {#if settings.download_folder}<p class="muted">Completed downloads · <code>{settings.download_folder}</code></p>{/if}
      {/if}
    </form>
  {/if}
</section>

{#if picking !== undefined}
  {@const pickID = picking}
  <div class="browse-modal-backdrop" role="presentation" onclick={(event) => { if (event.target === event.currentTarget) { picking = undefined; listing = undefined } }}>
    <div class="folder-picker" role="dialog" aria-modal="true" aria-label="Choose folder">
      <header class="row spread">
        <h2>Choose folder</h2>
        <button type="button" class="icon-button" aria-label="Close folder picker" onclick={() => { picking = undefined; listing = undefined }}><Icon name="close" size={16} /></button>
      </header>
      {#if listing?.path}
        <div class="row wrap">
          {#if listing.parent}<button type="button" class="text-button" onclick={() => openPicker(pickID, listing?.parent)}><Icon name="back" size={14} />Up</button>{/if}
          <code class="path">{listing.path}</code>
        </div>
      {:else}
        <p class="muted">Pick a starting location on the Soulseekarr server.</p>
      {/if}
      <ul class="folder-picker-list scroller">
        {#if listingBusy}<li class="muted">Loading folders…</li>
        {:else if listing}
          {#each listing.entries as entry (entry.path)}
            <li><button type="button" onclick={() => openPicker(pickID, entry.path)}><Icon name="Shares" size={15} />{entry.name}</button></li>
          {:else}
            <li class="muted">No subfolders here.</li>
          {/each}
        {/if}
      </ul>
      <div class="row wrap">
        {#if listing?.path}<button type="button" class="primary" onclick={() => choosePath(listing!.path!)}>Use this folder</button>{/if}
        <button type="button" onclick={() => { picking = undefined; listing = undefined }}>Cancel</button>
      </div>
    </div>
  </div>
{/if}

<script lang="ts">
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import { api, title } from './model'
  import type { ShareFolder, ShareView, StorageSettings } from './model'

  let { view, demo, notify, showError, onSaved }: {
    view?: ShareView; demo: boolean; notify: (text: string) => void; showError: (e: unknown) => void; onSaved: () => void;
  } = $props()
  let settings = $state<StorageSettings>()
  let folders = $state<(ShareFolder & { id: number })[]>([])
  let nextID = 0
  let saving = $state(false)
  let changed = $derived(JSON.stringify(folders.map(({ name, path }) => ({ name, path }))) !== JSON.stringify(settings?.share_folders))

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
</script>

<section class="panel settings-card stack share-settings">
  <div>
    <h2>Shared folders</h2>
    <p class="muted">{demo ? 'Folders are indexed locally in demo mode. Live uploads need a Soulseek connection.' : 'Soulseek peers can browse files here by share name. Enter the full folder path on the Soulseekarr server.'}</p>
  </div>
  {#if settings}
    {#if settings.shares_env}<p class="muted">Set by the <code>{settings.shares_env}</code> environment variable.</p>{/if}
    <form class="stack" onsubmit={(e) => { e.preventDefault(); void save() }}>
      {#each folders as folder, i (folder.id)}
        {@const scan = view?.roots.find(root => root.name === folder.name)}
        <div class="share-edit">
          <label>Share name<input bind:value={folder.name} readonly={Boolean(settings.shares_env)} required maxlength="96" /></label>
          <label>Folder path<input bind:value={folder.path} readonly={Boolean(settings.shares_env)} required /></label>
          {#if !settings.shares_env}<button type="button" aria-label={'Remove ' + (folder.name || 'folder ' + (i + 1))} onclick={() => folders = folders.filter(x => x.id !== folder.id)}>Remove</button>{/if}
          {#if scan}<small class="share-scan" class:positive={scan.status === 'ready'}>{scan.error || (scan.status === 'ready' ? scan.file_count + ' files indexed' : title(scan.status))}</small>{/if}
        </div>
      {:else}
        <p class="muted">No folders shared.</p>
      {/each}
      {#if !settings.shares_env}
        <div class="row wrap">
          <button type="button" disabled={folders.length >= 32 || saving} onclick={() => folders = [...folders, { name: '', path: '', id: nextID++ }]}><Icon name="plus" size={16} />Add folder</button>
          <button class="primary" disabled={!changed || saving}>Save shared folders</button>
        </div>
      {/if}
    </form>
  {/if}
</section>

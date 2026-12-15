<script lang="ts">
  import { onMount } from 'svelte'
  import { api } from './model'
  import type { TrafficSettings, TransferWindow } from './model'
  import WeekSchedule from './WeekSchedule.svelte'

  let { page, current, notify, showError }: {
    page?: 'transfers' | 'schedule'; current?: TransferWindow; notify: (text: string) => void; showError: (e: unknown) => void;
  } = $props()
  const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'Local'
  const timeZones = ['Local', 'UTC', ...(Intl.supportedValuesOf?.('timeZone') ?? [])]
  let draft = $state<TrafficSettings>()
  let savedLimits = $state('')
  let savedSchedule = $state('')
  let saving = $state(false)
  let failed = $state(false)
  let dirty = $derived(Boolean(draft && (page === 'schedule' ? JSON.stringify(draft.schedule) !== savedSchedule : JSON.stringify(draft.limits) !== savedLimits)))

  function useBrowserZone(value: TrafficSettings) {
    if (!value.schedule.enabled && !value.schedule.hours.length && value.schedule.time_zone === 'Local') {
      value.schedule.time_zone = browserZone
    }
  }
  onMount(() => {
    void api<TrafficSettings>('/settings/traffic').then(value => {
      useBrowserZone(value)
      savedLimits = JSON.stringify(value.limits)
      savedSchedule = JSON.stringify(value.schedule)
      draft = value
    }).catch(e => { failed = true; showError(e) })
  })
  async function save() {
    if (!draft) return
    const part = page === 'schedule' ? 'schedule' : 'limits'
    const changes = $state.snapshot(draft[part])
    const sent = JSON.stringify(changes)
    saving = true
    try {
      const latest = await api<TrafficSettings>('/settings/traffic')
      const value = await api<TrafficSettings>('/settings/traffic', 'PUT', { ...latest, [part]: changes })
      if (part === 'limits') useBrowserZone(value)
      if (JSON.stringify(draft.limits) === (part === 'limits' ? sent : savedLimits)) draft.limits = value.limits
      if (JSON.stringify(draft.schedule) === (part === 'schedule' ? sent : savedSchedule)) draft.schedule = value.schedule
      savedLimits = JSON.stringify(value.limits)
      savedSchedule = JSON.stringify(value.schedule)
      notify(part === 'limits' ? 'Transfer limits saved' : 'Schedule saved')
    } catch (e) { showError(e) }
    finally { saving = false }
  }
</script>

{#if page}
  <section class="settings-view" aria-labelledby="settings-traffic-title">
    <header class="settings-intro row spread wrap">
      <div>
        <h2 id="settings-traffic-title">{page === 'schedule' ? 'Weekly schedule' : 'Transfer limits'}</h2>
        {#if page === 'schedule'}<p class="muted">Choose when downloads and uploads can run.</p>{:else}<p class="muted">Speed limits are shared across transfers. Use 0 for unlimited.</p>{/if}
      </div>
      {#if page === 'schedule' && current?.scheduled}<span class:warning={!current.allowed} class:positive={current.allowed}>{current.allowed ? 'Transfers allowed now' : 'Paused by schedule'}</span>{/if}
    </header>
    {#if draft}
      <form class="settings-form" onsubmit={(e) => { e.preventDefault(); void save() }}>
        {#if page === 'transfers'}
          <label class="settings-field"><span>Max upload speed</span><span class="traffic-unit"><input type="number" min="0" max="1048576" required bind:value={draft.limits.max_upload_kib} /><small>KiB/s</small></span></label>
          <label class="settings-field"><span>Max download speed</span><span class="traffic-unit"><input type="number" min="0" max="1048576" required bind:value={draft.limits.max_download_kib} /><small>KiB/s</small></span></label>
          <label class="settings-field"><span>Max peer connections</span><input type="number" min="8" max="256" required bind:value={draft.limits.max_connections} /></label>
          <div class="settings-field">
            <div class="settings-value"><label for="settings-upload-slots">Upload slots</label><small id="upload-slots-help">Use 0 to turn off uploads.</small></div>
            <input id="settings-upload-slots" aria-describedby="upload-slots-help" type="number" min="0" max="16" required bind:value={draft.limits.upload_slots} />
          </div>
          <label class="settings-field"><span>Concurrent downloads</span><input type="number" min="1" max="32" required bind:value={draft.limits.max_downloads} /></label>
          <label class="settings-field"><span>Downloads per peer</span><input type="number" min="1" max={draft.limits.max_downloads} required bind:value={draft.limits.max_per_peer} /></label>
        {:else}
          <div class="settings-field settings-toggle">
            <div class="settings-value"><label for="settings-schedule-enabled">Enable schedule</label><small id="schedule-help">Downloads resume from their saved progress during allowed hours.</small></div>
            <input id="settings-schedule-enabled" type="checkbox" aria-describedby="schedule-help" bind:checked={draft.schedule.enabled} />
          </div>
          <label class="settings-field"><span>Time zone</span><input list="schedule-zones" bind:value={draft.schedule.time_zone} required maxlength="64" /></label>
          <datalist id="schedule-zones">{#each timeZones as zone}<option value={zone}>{zone === 'Local' ? 'Server local time' : zone}</option>{/each}</datalist>
          <div class="schedule-calendar"><WeekSchedule allowed={draft.schedule.hours} onChange={(hours) => { if (draft) draft.schedule.hours = hours }} /></div>
        {/if}
        <div class="settings-actions"><button class="primary" disabled={saving || !dirty}>{page === 'schedule' ? 'Save schedule' : 'Save transfer limits'}</button></div>
      </form>
    {:else}
      <p class="muted">{failed ? 'Transfer settings could not be loaded.' : 'Loading transfer settings…'}</p>
    {/if}
  </section>
{/if}

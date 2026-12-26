<script lang="ts">
  import type { Job, JobFile, Result } from './model'
  import { bytes } from './model'

  let { job, results, attaching, running, searched, searching, attach, close }: {
    job: Job
    results: Result[]
    attaching: boolean
    running: boolean
    searched: boolean
    searching: boolean
    attach: (matches: { file_id: string; result_id: string }[]) => void
    close: () => void
  } = $props()

  let missing = $derived(job.files.filter(f => f.status !== 'completed'))
  let folder = $state('')
  let edits = $state<Record<string, string>>({})

  function titleKey(name: string) {
    const prefix = job.title.replace(/\s*\[[^\]]+\]$/, '') + ' - '
    if (name.toLowerCase().startsWith(prefix.toLowerCase())) name = name.slice(prefix.length)
    return name.normalize('NFKC').toLowerCase().replace(/\.[^.]+$/, '')
      .replace(/^[\s[(]*\d{1,3}[\s\])._-]+/, '').replace(/[^\p{L}\p{N}]/gu, '')
  }

  function compatible(track: JobFile, source: Result) {
    return source.format === track.format && !source.queued_job && source.size > 0
      && !job.files.some(f => f.id === source.id || f.source_id === source.id)
      && (!source.sample_rate || !track.sample_rate || source.sample_rate === track.sample_rate)
      && (!source.bit_depth || !track.bit_depth || source.bit_depth === track.bit_depth)
      && (!source.duration || !track.duration || Math.abs(source.duration - track.duration) <= 3)
  }

  function review(files: Result[]) {
    const rows = missing.map(track => {
      const options = files.filter(source => compatible(track, source))
      const key = titleKey(track.name)
      const exact = options.filter(source => key && titleKey(source.name) === key)
      return { track, options, suggestion: exact.length === 1 ? exact[0].id : '' }
    })
    const suggestions = rows.map(row => row.suggestion)
    for (const row of rows) {
      if (suggestions.indexOf(row.suggestion) !== suggestions.lastIndexOf(row.suggestion)) row.suggestion = ''
    }
    return rows
  }

  let releases = $derived.by(() => {
    const groups = new Map<string, Result[]>()
    for (const result of results) {
      const key = JSON.stringify([result.peer, result.folder])
      if (!groups.has(key)) groups.set(key, [])
      groups.get(key)!.push(result)
    }
    return Array.from(groups, ([key, files]) => {
      const rows = review(files)
      return { key, peer: files[0].peer, path: files[0].folder, rows, count: rows.filter(row => row.suggestion).length }
    }).filter(group => group.rows.some(row => row.options.length)).sort((a, b) => b.count - a.count)
  })
  let current = $derived(releases.find(group => group.key === folder))
  let matches = $derived((current?.rows ?? []).flatMap(({ track, options, suggestion }) => {
    const id = edits[track.id] ?? suggestion
    return options.some(source => source.id === id) ? [{ file_id: track.id, result_id: id }] : []
  }))
  let duplicate = $derived(new Set(matches.map(m => m.result_id)).size !== matches.length)
</script>

{#if releases.length}
  <select aria-label="Release folder" disabled={attaching} value={folder} onchange={e => { folder = e.currentTarget.value; edits = {} }}>
    <option value="">Choose a peer and release folder</option>
    {#each releases as group (group.key)}
      <option value={group.key}>{group.count}/{missing.length} title matches · {group.peer} · {group.path}</option>
    {/each}
  </select>
{/if}
<div class="match-results">
  {#if current}
    {#each current.rows as row (row.track.id)}
      <label>
        <strong>{row.track.name} · {bytes(row.track.size)}</strong>
        <select disabled={attaching || !row.options.length} value={edits[row.track.id] ?? row.suggestion} onchange={e => edits[row.track.id] = e.currentTarget.value}>
          <option value="">{row.options.length ? 'Keep current source' : 'No compatible file'}</option>
          {#each row.options as option (option.id)}
            <option value={option.id}>{option.name} · {bytes(option.size)}</option>
          {/each}
        </select>
      </label>
    {/each}
  {:else}
    <p class="empty">{releases.length ? 'Choose a folder to review track matches.' : searching ? 'Searching peers…' : searched ? 'No compatible files. Try a shorter release title.' : 'Search by album title to find another copy of the unfinished tracks.'}</p>
  {/if}
</div>
<footer class="row spread wrap">
  <span class="muted">{duplicate ? 'Choose each source only once.' : matches.length + ' of ' + missing.length + ' selected · Selected tracks restart from zero.'}</span>
  <div class="row">
    <button disabled={attaching} onclick={close}>Cancel</button>
    <button class="primary" disabled={attaching || duplicate || !matches.length || ['verifying','canceled','completed'].includes(job.status)} onclick={() => attach(matches)}>
      {attaching ? 'Attaching…' : running ? 'Pause & attach selected' : 'Attach selected'}
    </button>
  </div>
</footer>

<style>
  label { display: grid; grid-template-columns: 1fr 1fr; align-items: center; gap: 10px; padding: 10px; border-bottom: 1px solid var(--line); }
  strong { overflow-wrap: anywhere; font-size: .88rem; }
  select { min-width: 0; width: 100%; }
  @media (max-width: 640px) { label { grid-template-columns: 1fr; } }
</style>

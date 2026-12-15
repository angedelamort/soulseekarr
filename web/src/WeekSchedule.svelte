<script lang="ts">
  let { allowed, onChange }: { allowed: number[]; onChange: (hours: number[]) => void } = $props()
  const days = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday']
  const hours = Array.from({ length: 24 }, (_, hour) => hour)
  const slots = Array.from({ length: 168 }, (_, slot) => slot)
  const format = (hour: number) => String(hour % 24).padStart(2, '0') + ':00'
  const dayOf = (slot: number) => Math.floor(slot / 24)
  const nameOf = (slot: number) => `${days[dayOf(slot)]} ${format(slot % 24)}–${format(slot % 24 + 1)}`
  let allowPaint = $state(true)
  let focused = $state(0)
  let grid = $state<HTMLDivElement>()
  let dragging: { pointer: number; last: number; allow: boolean } | undefined
  let painted = $derived(new Set(allowed))

  function edit(targets: number[], allow: boolean) {
    const next = new Set(painted)
    for (const slot of targets) {
      if (allow) next.add(slot)
      else next.delete(slot)
    }
    onChange([...next].sort((a, b) => a - b))
  }
  function startPaint(event: PointerEvent, slot: number) {
    if (event.button !== 0 || dragging) return
    const button = event.currentTarget as HTMLButtonElement
    button.setPointerCapture(event.pointerId)
    dragging = { pointer: event.pointerId, last: slot, allow: allowPaint }
    edit([slot], allowPaint)
  }
  function continuePaint(event: PointerEvent) {
    if (dragging?.pointer !== event.pointerId) return
    const target = document.elementFromPoint(event.clientX, event.clientY)?.closest<HTMLButtonElement>('button[data-hour]')
    if (!target || !grid?.contains(target)) return
    const slot = Number(target.dataset.hour)
    const from = dragging.last
    if (slot === from) return
    const dayStep = dayOf(slot) - dayOf(from)
    const hourStep = slot % 24 - from % 24
    const steps = Math.max(Math.abs(dayStep), Math.abs(hourStep))
    const path = Array.from({ length: steps }, (_, i) => {
      const fraction = (i + 1) / steps
      return (dayOf(from) + Math.round(dayStep * fraction)) * 24 + from % 24 + Math.round(hourStep * fraction)
    })
    edit(path, dragging.allow)
    dragging.last = slot
  }
  function stopPaint(event: PointerEvent) {
    if (dragging?.pointer === event.pointerId) dragging = undefined
  }
  function navigate(event: KeyboardEvent, slot: number) {
    const mobile = matchMedia('(max-width: 620px)').matches
    let day = dayOf(slot), hour = slot % 24
    switch (event.key) {
      case 'ArrowLeft': if (mobile) day--; else hour--; break
      case 'ArrowRight': if (mobile) day++; else hour++; break
      case 'ArrowUp': if (mobile) hour--; else day--; break
      case 'ArrowDown': if (mobile) hour++; else day++; break
      case 'Home': hour = 0; break
      case 'End': hour = 23; break
      default: return
    }
    event.preventDefault()
    focused = Math.min(6, Math.max(0, day)) * 24 + Math.min(23, Math.max(0, hour))
    grid?.querySelector<HTMLButtonElement>(`[data-hour="${focused}"]`)?.focus()
  }
</script>

<div class="week-editor stack">
  <div class="row wrap week-tools" role="group" aria-label="Painting controls">
    <button type="button" class:active={allowPaint} aria-pressed={allowPaint} onclick={() => allowPaint = true}><span class="week-swatch allowed"></span>Allow</button>
    <button type="button" class:active={!allowPaint} aria-pressed={!allowPaint} onclick={() => allowPaint = false}><span class="week-swatch"></span>Pause</button>
    <small>Select a color and paint hourly blocks.</small>
  </div>
  <div class="row wrap week-presets" role="group" aria-label="Schedule presets">
    <button type="button" onclick={() => edit(slots.filter(slot => slot % 24 >= 22 || slot % 24 < 7), true)}>Add nights · 22–07</button>
    <button type="button" onclick={() => edit(slots.filter(slot => dayOf(slot) < 5 && slot % 24 >= 9 && slot % 24 < 17), true)}>Add weekdays · 09–17</button>
    <button type="button" class="text-button" disabled={allowed.length === 0} onclick={() => onChange([])}>Clear hours</button>
  </div>
  <div class="week-grid" role="group" aria-label="Weekly transfer hours" bind:this={grid}>
    {#each days as day, index}<span class="week-day" style:--day={index + 2} aria-hidden="true">{day.slice(0, 3)}</span>{/each}
    {#each hours.filter(hour => hour % 3 === 0) as hour}<span class="week-hour" style:--hour={hour + 2} aria-hidden="true">{format(hour).slice(0, 2)}</span>{/each}
    {#each slots as slot}
      <button class="schedule-cell" class:allowed={painted.has(slot)} type="button" data-hour={slot}
        style:--day={dayOf(slot) + 2} style:--hour={slot % 24 + 2}
        aria-label={nameOf(slot)} title={nameOf(slot)} aria-pressed={painted.has(slot)} tabindex={slot === focused ? 0 : -1}
        onfocus={() => focused = slot} onkeydown={(e) => navigate(e, slot)}
        onpointerdown={(e) => startPaint(e, slot)} onpointermove={continuePaint} onlostpointercapture={stopPaint}
        onclick={(e) => { if (e.detail === 0) edit([slot], allowPaint) }}></button>
    {/each}
  </div>
</div>

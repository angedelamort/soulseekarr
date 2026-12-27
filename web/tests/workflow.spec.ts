import { expect, test } from '@playwright/test'
import { createServer } from 'node:http'
import { once } from 'node:events'
import type { Job, Upload } from '../src/model'

test.afterEach(async ({ page }) => {
  const session = await page.request.get('/api/v1/session')
  if (!session.ok()) return
  const { csrf_token } = await session.json() as { csrf_token?: string }
  const response = await page.request.get('/api/v1/searches')
  if (!response.ok()) return
  const searches = await response.json() as { id: string; status: string }[]
  const headers = csrf_token ? { 'X-CSRF-Token': csrf_token } : undefined
  await Promise.all(searches.filter(search => search.status === 'running').map(search => page.request.delete('/api/v1/searches/' + search.id, { headers })))
})

test('shows individual track sources, browses the peer, and completes a download', async ({ page }) => {
  const failures: string[] = []
  page.on('pageerror', error => failures.push(error.message))
  await page.route('**/api/v1/searches/*', route => route.abort())
  let allowBrowse!: () => void
  const browseReady = new Promise<void>(resolve => { allowBrowse = resolve })
  await page.route('**/api/v1/browse/*', async route => { await browseReady; await route.continue() })
  await page.goto('/')
  await expect(page.getByRole('link', { name: 'Search', exact: true })).toHaveAttribute('aria-current', 'page')
  await page.getByRole('textbox', { name: 'Search Soulseek' }).fill('Meridian')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.getByRole('checkbox', { name: 'Select Meridian', exact: true })).toHaveCount(3)
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeVisible()
  if (!test.info().project.use.isMobile) {
    expect(await page.locator('body').evaluate(el => el.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true })))).toBe(false)
    await page.getByRole('button', { name: 'Browse needlecraft', exact: true }).click({ button: 'right' })
    await page.locator('.context-menu').getByRole('button', { name: 'Browse needlecraft' }).click()
  } else {
    await page.getByRole('button', { name: 'Browse needlecraft', exact: true }).click()
  }
  const browse = page.getByRole('region', { name: 'Shares from needlecraft' })
  await expect(browse.getByRole('status')).toHaveText('Waiting for the peer’s share list…')
  const nav = page.getByRole('navigation', { name: 'Main navigation' })
  await nav.getByRole('link', { name: 'Search' }).click()
  await expect(page.getByRole('textbox', { name: 'Search Soulseek' })).toHaveValue('Meridian')
  await expect(page.getByRole('checkbox', { name: 'Select Meridian', exact: true })).toHaveCount(3)
  await nav.getByRole('link', { name: 'Browse' }).click()
  allowBrowse()
  await browse.getByRole('button', { name: 'Favorite needlecraft' }).click()
  await expect(browse.getByRole('button', { name: 'Unfavorite needlecraft' })).toHaveAttribute('aria-pressed', 'true')
  await expect(browse.getByRole('navigation', { name: 'Remote folder' }).getByRole('button', { name: 'Night Atlas' })).toHaveAttribute('aria-current', 'location')
  await browse.getByRole('button', { name: 'Queue 02. Meridian.flac', exact: true }).click()
  await page.getByRole('link', { name: 'View transfer' }).click()
  const detail = page.getByRole('region', { name: 'Transfer details' })
  await expect(detail.getByText('1 of 1 files complete')).toBeVisible({ timeout: 12000 })
  await expect(detail.getByRole('button', { name: 'Import with Lidarr' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Transfers', exact: true })).toHaveAttribute('aria-current', 'page')
  const jobLink = page.locator('.job-row').getByRole('link', { name: '02. Meridian.flac', exact: false }).first()
  const href = await jobLink.getAttribute('href')
  await jobLink.click({ button: 'right' })
  const menu = page.locator('.transfer-page .context-menu')
  await expect(menu.getByRole('button', { name: 'Send to Lidarr' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(menu).toBeHidden()
  await page.getByRole('button', { name: 'Clear completed' }).click()
  await expect(page.locator(`.job-row a[href="${href}"]`)).toHaveCount(0)
  await page.getByRole('button', { name: /^History \d+$/ }).click()
  await page.locator(`.job-row a[href="${href}"]`).click()
  await expect(detail.getByText('1 of 1 files complete')).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(await page.evaluate(() => window.innerWidth))
  await nav.getByRole('link', { name: 'Browse' }).click()
  await page.reload()
  await expect(page.getByRole('complementary', { name: 'Peers' }).getByRole('button', { name: 'needlecraft', exact: true })).toBeVisible()
  expect(failures).toEqual([])
})

test('searches one username and opens a typed remote folder', async ({ page }) => {
  await page.goto('/')
  await page.getByRole('textbox', { name: 'Search Soulseek' }).fill('Meridian')
  await page.getByRole('textbox', { name: 'Search username' }).fill('needlecraft')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.getByRole('checkbox', { name: 'Select Meridian', exact: true })).toHaveCount(1)
  await expect(page.getByText('archivist')).toHaveCount(0)
  await expect(page.getByText('matching files from needlecraft')).toBeVisible()
  await page.getByRole('button', { name: 'Browse needlecraft', exact: true }).click()
  const browse = page.getByRole('region', { name: 'Shares from needlecraft' })
  await expect(browse.getByRole('searchbox', { name: 'Filter folders and files' })).toBeVisible()
  await browse.getByRole('navigation', { name: 'Remote folder' }).getByRole('button', { name: 'Shared folders' }).click()
  await browse.getByRole('searchbox', { name: 'Filter folders and files' }).fill('Night')
  await expect(browse.getByRole('button', { name: 'Music', exact: true })).toBeVisible()
  await browse.getByRole('searchbox', { name: 'Filter folders and files' }).fill('')
  await browse.getByRole('button', { name: 'Edit remote path' }).click()
  await browse.getByRole('textbox', { name: 'Remote folder path' }).fill('Music\\Juniper Static\\Night Atlas')
  await browse.getByRole('button', { name: 'Open remote folder' }).click()
  await expect(browse.getByRole('navigation', { name: 'Remote folder' }).getByRole('button', { name: 'Night Atlas' })).toHaveAttribute('aria-current', 'location')
  await expect(browse.getByRole('button', { name: 'Queue 02. Meridian.flac', exact: true })).toBeVisible()
})

test('shows a browse failure and refreshes the peer without a modal', async ({ page }) => {
  let first = true
  await page.route('**/api/v1/browse/*', async route => {
    if (!first) return route.continue()
    first = false
    const response = await route.fetch()
    await route.fulfill({ response, json: {
      ...await response.json(), status: 'failed', files: [], error: 'The peer disconnected before sending its share list.',
    } })
  })
  await page.goto('/#browse')
  await page.getByRole('textbox', { name: 'Find a peer' }).fill('archivist')
  await page.getByRole('button', { name: 'Find peer', exact: true }).click()
  const browse = page.getByRole('region', { name: 'Shares from archivist' })
  await expect(browse.getByRole('alert')).toHaveText('The peer disconnected before sending its share list.')
  await browse.getByRole('button', { name: 'Refresh share list' }).click()
  await browse.getByRole('button', { name: 'Music', exact: true }).click()
  await browse.getByRole('button', { name: 'Juniper Static', exact: true }).click()
  await browse.getByRole('button', { name: 'Night Atlas', exact: true }).click()
  await browse.getByRole('checkbox', { name: 'Select 02. Meridian.mp3' }).check()
  await expect(browse.getByRole('button', { name: 'Queue 1 file', exact: true })).toBeEnabled()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(await page.evaluate(() => window.innerWidth))
})

test('queues one specific search result with its row icon', async ({ page }) => {
  await page.goto('/')
  await page.getByRole('textbox', { name: 'Search Soulseek' }).fill('Tidal Lock')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  const row = page.locator('.result-row').filter({ has: page.getByRole('button', { name: 'Browse needlecraft', exact: true }) })
  const queued = page.waitForResponse(response => response.request().method() === 'POST' && response.url().endsWith('/api/v1/transfers'))
  await row.getByRole('button', { name: 'Queue Tidal Lock', exact: true }).click()
  const response = await queued
  expect(response.ok()).toBeTruthy()
  expect(response.request().postDataJSON()).toEqual({
    search_id: expect.any(String), result_ids: [expect.any(String)], destination_profile: 'music',
  })
  const job = await response.json()
  expect(job.files.map((file: { name: string }) => file.name)).toEqual(['03. Tidal Lock.flac'])
  await expect(page.getByRole('link', { name: 'View transfer' })).toHaveAttribute('href', '#transfers/' + job.id)
  await page.getByRole('link', { name: 'View transfer' }).click()
  const detail = page.getByRole('region', { name: 'Transfer details' })
  await expect(detail.getByText('1 of 1 files complete')).toBeVisible({ timeout: 12000 })
  await detail.getByRole('button', { name: job.files[0].path, exact: true }).click()
  const browse = page.getByRole('region', { name: 'Shares from needlecraft' })
  await expect(browse.getByRole('navigation', { name: 'Remote folder' }).getByRole('button', { name: 'Night Atlas' })).toHaveAttribute('aria-current', 'location')
})

test('opens the peer and individual remote folders from transfer details', async ({ page }) => {
  const now = new Date().toISOString()
  const folders = ['0/aespa/LEMONADE (2026) (d685037e-a15f-4cd1-8bad-16225120fa58)', '0/aespa/Bonus tracks']
  const job: Job = {
    id: 'failed-album-fixture', title: 'LEMONADE', peer: 'semicolon7645', destination_profile: 'music',
    status: 'failed', directory: 'album', created_at: now, updated_at: now,
    files: ['First.flac', 'Second.flac', 'Bonus.flac'].map((name, i) => ({
      id: String(i), name, peer: 'semicolon7645', path: folders[i === 2 ? 1 : 0] + '/' + name, folder: folders[i === 2 ? 1 : 0],
      format: 'flac', size: 1024, bitrate: null, duration: null, sample_rate: null, bit_depth: null,
      free_slot: true, speed: null, queue: null, attempts: 1,
      status: i === 2 ? 'failed' : 'completed', downloaded_bytes: i === 2 ? 0 : 1024, bytes_per_second: 0,
    })),
  }
  await page.route('**/api/v1/transfers?limit=100&group=all', route => route.fulfill({ json: {
    items: [job], total: 1, counts: { all: 1, active: 0, queued: 0, completed: 0, needs_attention: 1, history: 0, outgoing: 0 },
  } }))
  await page.route('**/api/v1/browse', route => {
    expect(route.request().postDataJSON()).toEqual({ peer: job.peer })
    return route.fulfill({ json: { id: 'browse-fixture', peer: job.peer, status: 'completed', files: job.files, created_at: now } })
  })
  await page.goto('/#transfers/' + job.id)
  const detail = page.getByRole('region', { name: 'Transfer details' })
  const browse = page.getByRole('region', { name: 'Shares from ' + job.peer })
  const crumbs = browse.getByRole('navigation', { name: 'Remote folder' })
  await detail.getByRole('button', { name: folders[0], exact: true }).click()
  await expect(crumbs.getByRole('button', { name: folders[0].split('/').at(-1), exact: true })).toHaveAttribute('aria-current', 'location')
  await expect(page.getByRole('link', { name: 'Browse', exact: true })).toHaveAttribute('aria-current', 'page')
  await page.goBack()
  await detail.getByRole('button', { name: folders[1], exact: true }).click()
  await expect(crumbs.getByRole('button', { name: 'Bonus tracks', exact: true })).toHaveAttribute('aria-current', 'location')
  await page.goBack()
  await detail.getByRole('button', { name: job.peer, exact: true }).click()
  await expect(crumbs.getByRole('button', { name: 'Shared folders', exact: true })).toHaveAttribute('aria-current', 'location')
})

test('prioritizes an unfinished file from an existing browse transfer', async ({ page }) => {
  const now = new Date().toISOString()
  const job: Job = {
    id: 'existing-album', title: 'Fixture album', peer: 'fixture-peer', destination_profile: 'music',
    status: 'failed', directory: 'album', created_at: now, updated_at: now,
    files: ['Downloaded.flac', 'Failed.flac', 'Waiting.flac'].map((name, i) => ({
      id: String(i), name, peer: 'fixture-peer', path: 'Music/Album/' + name, folder: 'Music/Album',
      size: 1024, format: 'flac', bitrate: null, duration: null, sample_rate: null, bit_depth: null,
      free_slot: true, speed: null, queue: null, attempts: i === 2 ? 0 : 1,
      status: ['completed', 'failed', 'queued'][i], downloaded_bytes: i === 0 ? 1024 : 0, bytes_per_second: 0,
    })),
  }
  function source(file: Job['files'][number]) {
    return { queued_job: job.id, queued_job_status: job.status, queued_file_status: file.status }
  }
  await page.route('**/api/v1/browse', route => route.fulfill({ json: {
    id: 'existing-browse', peer: job.peer, status: 'completed', created_at: now,
    files: job.files.map(file => ({ ...file, ...source(file) })),
  } }))
  await page.route('**/api/v1/transfers/sources?peer=fixture-peer', route => route.fulfill({ json: Object.fromEntries(job.files.map(file => [file.id, source(file)])) }))
  await page.route('**/api/v1/transfers/existing-album/files/2/retry', route => {
    expect(route.request().method()).toBe('POST')
    job.status = 'queued'
    job.priority_file = '2'
    return route.fulfill({ json: job })
  })
  await page.goto('/#browse')
  await page.getByRole('textbox', { name: 'Find a peer' }).fill(job.peer)
  await page.getByRole('button', { name: 'Find peer', exact: true }).click()
  await page.getByRole('button', { name: 'Tree folder Music', exact: true }).click()
  await page.getByRole('button', { name: 'Tree folder Album', exact: true }).click()
  const downloaded = page.locator('.browse-row').filter({ hasText: 'Downloaded.flac' })
  const failure = page.locator('.browse-row').filter({ hasText: 'Failed.flac' })
  const waiting = page.locator('.browse-row').filter({ hasText: 'Waiting.flac' })
  await expect(downloaded.getByRole('link', { name: 'Downloaded', exact: true })).toBeVisible()
  await expect(failure.getByRole('button', { name: 'Retry file Failed.flac' })).toBeEnabled()
  const response = page.waitForResponse(r => r.url().endsWith('/existing-album/files/2/retry'))
  await waiting.getByRole('button', { name: 'Download next Waiting.flac' }).click()
  expect((await response).ok()).toBeTruthy()
  await expect(page.getByRole('status').getByText('Selected file queued next')).toBeVisible()
  job.status = 'failed'
  job.files[2].status = 'completed'
  await expect(waiting.getByRole('link', { name: 'Downloaded', exact: true })).toBeVisible()
  await expect(failure.getByRole('button', { name: 'Retry file Failed.flac' })).toBeEnabled()
})

test('matches another peer or local file to an unfinished album track', async ({ page }) => {
  const now = new Date().toISOString()
  const size = 75 * 1024 * 1024
  const job: Job = {
    id: 'match-album', title: 'aespa - LEMONADE [FLAC]', peer: 'semicolon7645', destination_profile: 'music',
    status: 'failed', directory: 'album', created_at: now, updated_at: now,
    files: ['aespa - LEMONADE - 09 - My Plan.flac', 'aespa - LEMONADE - 10 - ’Til We Die.flac', 'aespa - LEMONADE - 11 - LEMONADE.flac'].map((name, i) => ({
      id: String(i), name, peer: 'semicolon7645', path: 'Music/aespa/LEMONADE/' + name, folder: 'Music/aespa/LEMONADE',
      size, format: 'flac', bitrate: null, duration: 210, sample_rate: 96000, bit_depth: 24,
      free_slot: true, speed: null, queue: null, attempts: 1,
      status: ['completed', 'failed', 'queued'][i], downloaded_bytes: i === 0 ? size : 0, bytes_per_second: 0,
    })),
  }
  const alternate = { ...job.files[1], id: 'alternate-result', peer: 'another-peer', name: '10. Til We Die.flac', path: 'Music/aespa/LEMONADE/10. Til We Die.flac' }
  const local = { ...job.files[2], id: 'local-result', peer: 'Shared library', name: '11. LEMONADE.flac', path: 'Music/aespa/LEMONADE/11. LEMONADE.flac' }
  await page.route('**/api/v1/transfers?limit=100&group=all', route => route.fulfill({ json: {
    items: [job], total: 1, counts: { all: 1, active: 0, queued: job.status === 'queued' ? 1 : 0, completed: 0, needs_attention: job.status === 'failed' ? 1 : 0, history: 0, outgoing: 0 },
  } }))
  const search = { id: 'matching-search', query: 'aespa Til We Die', count: 2, status: 'finished' }
  await page.route('**/api/v1/searches', route => {
    if (route.request().method() !== 'POST') return route.continue()
    if (route.request().postDataJSON().query === 'aespa LEMONADE') {
      return route.fulfill({ json: { ...search, id: 'release-search' } })
    }
    expect(route.request().postDataJSON()).toMatchObject({ query: search.query, filters: { extensions: ['flac'], min_sample_rate: 96000 } })
    expect(route.request().postDataJSON().filters.min_size).toBeLessThan(size)
    expect(route.request().postDataJSON().filters.max_size).toBeGreaterThan(size)
    return route.fulfill({ json: search })
  })
  await page.route(/\/api\/v1\/searches\/matching-search\/results\?/, route => route.fulfill({ json: {
    items: [alternate, { ...alternate, id: 'different-quality', peer: 'lower-quality', sample_rate: 44100 }], total: 2, revision: 2, search,
  } }))
  await page.route(/\/api\/v1\/searches\/release-search\/results\?/, route => route.fulfill({ json: {
    items: [1, 2].map(i => ({ ...job.files[i], id: 'alt-' + i, peer: 'album-peer', folder: 'Alternate', name: job.files[i].name.split(' - ').slice(2).join(' - ') })),
    total: 2, revision: 1, search: { ...search, id: 'release-search' },
  } }))
  await page.route('**/api/v1/transfers/match-album/replace-release', route => {
    expect(route.request().postDataJSON()).toEqual({ search_id: 'release-search', matches: [
      { file_id: '1', result_id: 'alt-1' }, { file_id: '2', result_id: 'alt-2' },
    ] })
    for (const i of [1, 2]) {
      Object.assign(job.files[i], { source_id: 'alt-' + i, peer: 'album-peer', status: 'queued' })
    }
    return route.fulfill({ json: job })
  })
  await page.route('**/api/v1/transfers/match-album/files/1/replace-source', route => {
    expect(route.request().postDataJSON()).toEqual({ search_id: search.id, result_id: alternate.id })
    Object.assign(job.files[1], {
      source_id: alternate.id, peer: alternate.peer, path: alternate.path, status: 'queued',
      previous_sources: [
        { peer: job.peer, path: job.files[1].path, status: 'failed', size, downloaded_bytes: 1024, attempts: 4, error: 'Upload failed.' },
        { peer: 'album-peer', path: 'Edition\\10 - Alternate.flac', status: 'remote_queued', size, downloaded_bytes: 0, attempts: 1 },
      ],
    })
    job.status = 'queued'
    return route.fulfill({ json: job })
  })
  await page.route('**/api/v1/transfers/match-album/files/2/local-matches', route => route.fulfill({ json: [{
    file: local, source: { kind: 'share', path: local.path },
  }] }))
  await page.route('**/api/v1/transfers/match-album/files/2/replace-source', route => {
    expect(route.request().postDataJSON()).toEqual({ local_source: { kind: 'share', path: local.path } })
    Object.assign(job.files[2], { source_id: local.id, peer: local.peer, local_source: { kind: 'share', path: local.path }, status: 'queued' })
    Object.assign(job.files[1], { status: 'transferring', downloaded_bytes: size / 2, bytes_per_second: 65536 })
    return route.fulfill({ json: job })
  })
  await page.goto('/#transfers/' + job.id)
  const detail = page.getByRole('region', { name: 'Transfer details' })
  await detail.getByRole('button', { name: 'Content', exact: true }).click()
  await detail.getByRole('button', { name: 'Match another release' }).click()
  const release = page.getByRole('dialog', { name: 'Match another release' })
  await release.getByRole('button', { name: 'Search releases' }).click()
  await release.getByRole('combobox', { name: 'Release folder' }).selectOption({ index: 1 })
  await expect(release.getByText(/2 of 2 selected/)).toBeVisible()
  await expect(release.getByText(/My Plan/)).toHaveCount(0)
  await release.getByRole('button', { name: 'Attach selected' }).click()
  await expect(release).toHaveCount(0)
  await expect(detail.getByText('Source · album-peer')).toHaveCount(2)
  await detail.getByRole('button', { name: 'Collapse sources' }).click()
  await detail.getByRole('button', { name: 'Match another version of ' + job.files[1].name }).click()
  const dialog = page.getByRole('dialog', { name: 'Match another version' })
  await expect(dialog.getByRole('textbox', { name: 'Find replacement file' })).toHaveValue(search.query)
  await dialog.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(dialog.getByRole('button', { name: /lower-quality/ })).toBeDisabled()
  await dialog.getByRole('button', { name: /another-peer/ }).click()
  await dialog.getByRole('button', { name: 'Attach to album' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(detail.getByText('Source · another-peer')).toBeVisible()
  const toggle = detail.getByRole('button', { name: /3 sources/ })
  await expect(toggle).toHaveAttribute('aria-expanded', 'true')
  const original = detail.getByRole('row').filter({ hasText: 'Peer · semicolon7645' }).filter({ hasText: job.files[1].name })
  await expect(original).toContainText('Upload failed.')
  await expect(original).toContainText('4 attempts')
  await expect(detail.getByRole('row').filter({ hasText: 'Peer · album-peer' })).toContainText('10 - Alternate.flac')
  await expect(detail.getByRole('row').filter({ hasText: 'another-peer' })).toContainText(alternate.name)
  await toggle.click()
  await expect(original).toHaveCount(0)
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await toggle.click()
  await expect(original).toBeVisible()
  await detail.getByRole('button', { name: 'Match another version of ' + job.files[2].name }).click()
  await dialog.getByRole('button', { name: 'Local files' }).click()
  await dialog.getByRole('button', { name: 'Search', exact: true }).click()
  await dialog.getByRole('button', { name: /11\. LEMONADE\.flac/ }).click()
  await dialog.getByRole('button', { name: 'Attach to album' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(detail.getByText('Source · Shared library')).toBeVisible()
  const live = detail.getByRole('row').filter({ hasText: 'Current' }).filter({ hasText: 'another-peer' })
  await expect(live).toContainText('Downloading')
  await expect(live).toContainText('50.0%')
  await expect(live).toContainText('64 KiB/s')
  await expect(original).toContainText('Failed')
  await expect(detail.getByText('History unavailable')).toBeVisible()
  await detail.getByRole('button', { name: 'Collapse sources' }).click()
  await expect(detail.getByText('History unavailable')).toHaveCount(0)
  await detail.getByRole('button', { name: 'Expand sources' }).click()
  await expect(original).toBeVisible()
  await expect(detail.getByRole('button', { name: 'Play ' + job.files[0].name })).toBeVisible()
})

test('cancels a paused download directly from the queue', async ({ page }) => {
  await page.goto('/')
  const search = page.getByRole('textbox', { name: 'Search Soulseek' })
  await expect(search).toBeVisible()
  const { csrf_token } = await (await page.request.get('/api/v1/session')).json()
  const headers = { 'X-CSRF-Token': csrf_token }
  const traffic = await (await page.request.get('/api/v1/settings/traffic')).json()
  try {
    // Keep the job queued so the scheduler cannot complete it before it is paused.
    const closed = await page.request.put('/api/v1/settings/traffic', {
      headers, data: { ...traffic, schedule: { ...traffic.schedule, enabled: true, hours: [] } },
    })
    expect(closed.ok()).toBeTruthy()
    await search.fill('Low Orbit')
    await page.getByRole('button', { name: 'Search', exact: true }).click()
    const source = page.locator('.result-row').filter({ has: page.getByRole('button', { name: 'Browse needlecraft', exact: true }) })
    const queued = page.waitForResponse(response => response.request().method() === 'POST' && response.url().endsWith('/api/v1/transfers'))
    await source.getByRole('button', { name: 'Queue Low Orbit', exact: true }).click()
    const job: Job = await (await queued).json()
    await page.getByRole('navigation', { name: 'Main navigation' }).getByRole('link', { name: 'Transfers', exact: true }).click()
    await page.getByRole('button', { name: /^Queued \d+$/ }).click()
    const row = page.locator('.job-row').filter({ has: page.locator(`a[href="#transfers/${job.id}"]`) })
    await row.getByRole('button', { name: 'Pause', exact: true }).click()
    await expect(row.getByRole('button', { name: 'Resume', exact: true })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Transfer details' })).toHaveCount(0)
    await expect(row.getByRole('button', { name: 'Cancel', exact: true })).toHaveAttribute('title', 'Incomplete files are kept')
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(await page.evaluate(() => window.innerWidth))
    await row.getByRole('button', { name: 'Cancel', exact: true }).click()
    await expect(page.getByRole('button', { name: /^History \d+$/ })).toHaveAttribute('aria-pressed', 'true')
    await expect(row.getByText('Canceled', { exact: true })).toBeVisible()
    await expect(row.getByRole('button', { name: 'Cancel', exact: true })).toHaveCount(0)
    await expect(row.getByRole('button', { name: 'Resume', exact: true })).toHaveCount(0)
    const canceled: Job = await (await page.request.get('/api/v1/transfers/' + job.id)).json()
    expect(canceled.status).toBe('canceled')
  } finally {
    expect((await page.request.put('/api/v1/settings/traffic', { headers, data: traffic })).ok()).toBeTruthy()
  }
})

test('keeps the active album and its details in place between files', async ({ page }, testInfo) => {
  const now = new Date().toISOString()
  const job: Job = {
    id: 'album-fixture', title: 'Album fixture', peer: 'needlecraft', destination_profile: 'music',
    status: 'transferring', directory: 'album', created_at: now, updated_at: now,
    files: ['First.flac', 'Second.flac'].map((name, i) => ({
      id: String(i), name, peer: 'needlecraft', path: 'album/' + name, folder: 'album',
      format: 'flac', size: 1024, bitrate: null, duration: null, sample_rate: null, bit_depth: null,
      free_slot: true, speed: null, queue: null, attempts: i ? 0 : 1,
      status: i ? 'queued' : 'transferring', downloaded_bytes: i ? 0 : 512, bytes_per_second: i ? 0 : 512,
    })),
  }
  await page.addInitScript(() => {
    const NativeEventSource = window.EventSource
    window.EventSource = class extends NativeEventSource {
      constructor(url: string | URL, options?: EventSourceInit) {
        super(url, options)
        window.addEventListener('fixture-transfer-update', () => this.dispatchEvent(new Event('transfer.updated')))
      }
    }
  })
  await page.route('**/api/v1/transfers?limit=100&group=all', route => route.fulfill({ json: {
    items: [job], total: 1, counts: { all: 1, active: job.status === 'completed' ? 0 : 1, queued: 0, completed: job.status === 'completed' ? 1 : 0, needs_attention: 0, history: 0, outgoing: 0 },
  } }))
  await page.route('**/api/v1/status', async route => {
    const response = await route.fetch()
    const status = await response.json()
    const completed = job.status === 'completed'
    await route.fulfill({ response, json: { ...status, transfers: {
      active: completed ? 0 : 1, queued: 0, needs_attention: 0,
      bytes_per_second: job.files.reduce((sum, file) => sum + file.bytes_per_second, 0),
    } } })
  })
  await page.goto('/#transfers/' + job.id)
  const row = page.locator('.job-row').filter({ hasText: job.title })
  const detail = page.getByRole('region', { name: 'Transfer details' })
  const all = page.getByRole('button', { name: 'All 1', exact: true })
  await expect(row.getByText('Downloading', { exact: true })).toBeVisible()
  await expect(row.getByRole('button', { name: 'Cancel', exact: true })).toBeVisible()
  await expect(all).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('.rate')).toHaveText('↓ 512 B/s')
  if (testInfo.project.name === 'Desktop') {
    const divider = page.getByRole('separator', { name: 'Resize transfer details' })
    const box = (await divider.boundingBox())!
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
    await page.mouse.down()
    await page.mouse.move(box.x + box.width / 2, box.y - 60)
    await page.mouse.up()
    expect(Number(await divider.getAttribute('aria-valuenow'))).toBeGreaterThan(42)
  }
  await row.evaluate(element => element.setAttribute('data-original-row', 'true'))
  await detail.evaluate(element => element.setAttribute('data-original-detail', 'true'))

  async function update(state: string, label: string) {
    job.status = state
    await page.evaluate(() => window.dispatchEvent(new Event('fixture-transfer-update')))
    await expect(row.getByText(label, { exact: true })).toBeVisible()
    await expect(row).toHaveAttribute('data-original-row', 'true')
    await expect(detail).toHaveAttribute('data-original-detail', 'true')
    await expect(all).toHaveAttribute('aria-pressed', 'true')
  }
  Object.assign(job.files[0], { status: 'completed', downloaded_bytes: 1024, bytes_per_second: 0 })
  await update('negotiating', 'Downloading')
  await expect(detail.getByText('1 of 2 files complete', { exact: true })).toBeVisible()
  await detail.getByRole('button', { name: 'Content', exact: true }).click()
  await expect(detail.getByRole('table', { name: 'Transfer content' })).toBeVisible()
  await detail.getByLabel('Filter transfer files').selectOption('incomplete')
  await expect(detail.getByText('First.flac', { exact: true })).toHaveCount(0)
  await expect(detail.getByText('Second.flac', { exact: true })).toBeVisible()
  await expect(page.locator('.rate')).toHaveText('↓ 0 B/s')
  job.files[1].status = 'remote_queued'
  await update('remote_queued', 'Downloading')
  await expect(detail.getByRole('table', { name: 'Transfer content' }).getByText('Waiting on peer', { exact: true })).toBeVisible()
  await expect(row.locator('.transfer-status')).toHaveAttribute('data-status', 'transferring')
  job.files[1].status = 'file_connecting'
  await update('file_connecting', 'Downloading')
  await expect(detail.getByRole('table', { name: 'Transfer content' }).getByText('Opening file connection', { exact: true })).toBeVisible()
  Object.assign(job.files[1], { status: 'transferring', downloaded_bytes: 512, bytes_per_second: 512 })
  await update('transferring', 'Downloading')
  await expect(detail.getByRole('button', { name: 'Content', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(row.getByRole('progressbar')).toHaveAttribute('value', '1536')

  Object.assign(job.files[1], { status: 'failed', downloaded_bytes: 512, bytes_per_second: 0, error: 'The peer connection ended before the file was complete.' })
  job.error = job.files[1].error
  await update('failed', 'Failed')
  Object.assign(job.files[1], { status: 'transferring', downloaded_bytes: 512, bytes_per_second: 512, error: undefined })
  job.error = undefined
  await update('transferring', 'Downloading')

  Object.assign(job.files[1], { status: 'completed', downloaded_bytes: 1024, bytes_per_second: 0 })
  job.status = 'completed'
  await page.evaluate(() => window.dispatchEvent(new Event('fixture-transfer-update')))
  await expect(detail.getByText('No incomplete files', { exact: true })).toBeVisible()
  await detail.getByRole('button', { name: 'General', exact: true }).click()
  await expect(detail.getByText('2 of 2 files complete', { exact: true })).toBeVisible()
  await expect(all).toHaveAttribute('aria-pressed', 'true')
  await expect(row).toBeVisible()
  await expect(row.getByRole('button', { name: 'Cancel', exact: true })).toHaveCount(0)
  await expect(detail).toHaveAttribute('data-original-detail', 'true')
})

test('shows outgoing upload progress and content in the same details pane', async ({ page }) => {
  const now = new Date().toISOString()
  const upload: Upload = { id: 'upload-1', peer: 'listener', path: 'Music\\Album\\Track.flac', size: 4096,
    uploaded_bytes: 1024, bytes_per_second: 512, status: 'transferring', created_at: now, updated_at: now }
  let items = [upload]
  await page.route('**/api/v1/transfers/uploads', route => route.fulfill({ json: { items,
    counts: { all: 0, active: 0, queued: 0, completed: 0, needs_attention: 0, history: 0, outgoing: items.length } } }))
  await page.goto('/#transfers')
  await page.getByRole('button', { name: /^Outgoing/ }).click()
  const row = page.locator('.job-row').filter({ hasText: 'Track.flac' })
  await expect(row.getByText('Uploading', { exact: true })).toBeVisible()
  await expect(row.getByRole('progressbar')).toHaveAttribute('value', '1024')
  await row.getByRole('link').click()
  const detail = page.getByRole('region', { name: 'Transfer details' })
  await expect(detail.getByText('listener', { exact: true })).toBeVisible()
  await expect(detail.getByText('512 B/s', { exact: true })).toBeVisible()
  await detail.getByRole('button', { name: 'Content', exact: true }).click()
  await expect(detail.getByRole('table', { name: 'Transfer content' }).getByText('Track.flac', { exact: true })).toBeVisible()
  upload.uploaded_bytes = 3072
  await expect(row.getByRole('progressbar')).toHaveAttribute('value', '3072')
  await expect(detail.getByRole('button', { name: 'Content', exact: true })).toHaveAttribute('aria-pressed', 'true')
  items = []
  await expect(page.getByRole('heading', { name: 'No outgoing transfers' })).toBeVisible()
  await expect(detail).toHaveCount(0)
})

test('groups album tracks under each source and queues one copy', async ({ page }) => {
  const folder = 'Music/Fredz/Personne ne touche le ciel'
  const items = [
    { name: '10 - Outro.flac', peer: 'fast' },
    { name: '2 - Second.flac', peer: 'fast' },
    { name: '1 - Intro.flac', peer: 'slow' },
  ].map(({ name, peer }) => ({
    id: name, name, peer, folder, path: folder + '/' + name, size: 262144, format: 'flac',
    free_slot: true, speed: peer === 'fast' ? 2400000 : 1200000, queue: 0,
    duration: null, bitrate: null, sample_rate: null, bit_depth: null,
  }))
  const search = { id: 'album-test', query: 'Fredz', count: items.length, status: 'finished' }
  await page.route('**/api/v1/searches', route => route.request().method() === 'POST'
    ? route.fulfill({ json: search }) : route.continue())
  await page.route(/\/api\/v1\/searches\/album-test\/results\?/, route => route.fulfill({
    json: { items, total: items.length, revision: items.length, search },
  }))

  await page.route('**/api/v1/transfers', route => {
    if (route.request().method() !== 'POST') return route.continue()
    return route.fulfill({ json: { id: 'album-job', title: 'Personne ne touche le ciel', peer: 'fast', destination_profile: 'music', status: 'queued', directory: 'music', files: [] } })
  })
  await page.goto('/')
  await page.getByRole('button', { name: 'Albums', exact: true }).click()
  await page.getByRole('textbox', { name: 'Search Soulseek' }).fill(search.query)
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  const expand = page.getByRole('button', { name: 'Expand Personne ne touche le ciel' })
  const album = page.locator('.result-row').filter({ has: expand })
  await expect(album).toContainText('2 sources')
  await expect(page.getByRole('button', { name: 'Queue Personne ne touche le ciel from fast', exact: true })).toBeEnabled()
  await expand.click()
  const albumTitle = album.locator('.name-cell strong')
  const sourceTitles = page.locator('.result-row.source:not(.track) .name-cell strong')
  const fileTitles = page.locator('.result-row.track .name-cell strong')
  await expect(sourceTitles).toHaveText(['fast', 'slow'])
  await expect(fileTitles).toHaveText(['2 - Second.flac', '10 - Outro.flac', '1 - Intro.flac'])
  const albumLeft = await albumTitle.evaluate(title => title.getBoundingClientRect().left)
  const sourceLeft = await sourceTitles.first().evaluate(title => title.getBoundingClientRect().left)
  const fileLeft = await fileTitles.first().evaluate(title => title.getBoundingClientRect().left)
  const formatLeft = await page.locator('.result-row.track .format').first().evaluate(badge => badge.getBoundingClientRect().left)
  expect(sourceLeft - albumLeft).toBeGreaterThanOrEqual(10)
  expect(fileLeft).toBeGreaterThan(sourceLeft)
  expect(formatLeft).toBeGreaterThan(fileLeft)
  await expect(page.getByRole('checkbox', { name: 'Select Personne ne touche le ciel', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Browse fast', exact: true }).first()).toHaveText('')
  await page.getByRole('checkbox', { name: 'Select fast', exact: true }).check()
  await expect(page.getByRole('checkbox', { name: 'Select 2 - Second.flac' })).toBeChecked()
  await expect(page.getByRole('checkbox', { name: 'Select 1 - Intro.flac' })).not.toBeChecked()
  await expect(page.getByRole('button', { name: 'Queue 2 files' })).toBeVisible()
  const slow = page.waitForResponse(response => response.request().method() === 'POST' && response.url().endsWith('/api/v1/transfers'))
  await page.getByRole('button', { name: 'Queue tracks from slow', exact: true }).click()
  expect((await slow).request().postDataJSON().result_ids).toEqual(['1 - Intro.flac'])
  await expect(page.getByRole('button', { name: 'Queue Personne ne touche le ciel from fast', exact: true })).toBeEnabled()
  const fast = page.waitForResponse(response => response.request().method() === 'POST' && response.url().endsWith('/api/v1/transfers'))
  await page.getByRole('button', { name: 'Queue Personne ne touche le ciel from fast', exact: true }).click()
  expect((await fast).request().postDataJSON().result_ids).toEqual(['2 - Second.flac', '10 - Outro.flac'])
})

test('updates search results and completion when live events are unavailable', async ({ page }) => {
  await page.route('**/api/v1/events', route => route.abort())
  await page.route('**/api/v1/searches', route => {
    if (route.request().method() !== 'POST') return route.continue()
    const search = route.request().postDataJSON()
    return route.continue({ postData: { ...search, timeout_seconds: search.query === 'Meridian' ? 5 : 1 } })
  })
  await page.goto('/')
  const query = page.getByRole('textbox', { name: 'Search Soulseek' })
  const submit = page.getByRole('button', { name: 'Search', exact: true })
  const stop = page.getByRole('button', { name: 'Stop', exact: true })

  await query.fill('Meridian')
  await submit.click()
  await expect(page.getByRole('checkbox', { name: 'Select Meridian', exact: true }).first()).toBeVisible()
  await expect(stop).toBeVisible()
  await expect(page.getByText('Search complete', { exact: true })).toBeVisible({ timeout: 8000 })

  await query.fill('No match in demo')
  await submit.click()
  await expect(page.getByRole('heading', { name: 'No results found' })).toBeVisible()
  await expect(stop).toBeHidden()
})

test('runs diagnostics and creates a scoped key', async ({ page }) => {
  await page.goto('/#settings')
  const categories = page.getByRole('navigation', { name: 'Settings categories' })
  await expect(categories.getByRole('link', { name: 'General' })).toHaveAttribute('aria-current', 'page')
  await expect(page.getByRole('region', { name: 'General' }).getByText('Demo mode', { exact: true })).toBeVisible()
  await expect(page.getByText('Start Soulseekarr without demo mode, then connect the account here.')).toBeVisible()
  await expect(page.getByLabel('Completed downloads')).toBeVisible()
  await expect(page.getByLabel('Incomplete downloads')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Transfer limits' })).toHaveCount(0)
  await categories.getByRole('link', { name: 'Diagnostics' }).click()
  await expect(page.getByLabel('Completed downloads')).toHaveCount(0)
  await expect(page.getByText('Peer reachability', { exact: true })).toBeVisible()
  await expect(page.getByText('Share publication', { exact: true })).toBeVisible()
  await expect(page.getByText('Share discoverability', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Run checks' }).click()
  await expect(page.getByText('The configured folder is writable.').first()).toBeVisible()
  await categories.getByRole('link', { name: 'API keys' }).click()
  await page.getByRole('textbox', { name: 'API key name' }).fill('Browser fixture')
  await page.getByLabel('Permissions').selectOption('operator')
  await page.getByRole('button', { name: 'Create key' }).click()
  await expect(page.getByRole('button', { name: 'Copy key' })).toBeVisible()
  const key = await page.getByRole('textbox', { name: 'New API key' }).inputValue()
  expect((await page.request.get('/api/v1/settings/storage', { headers: { Authorization: 'Bearer ' + key } })).ok()).toBeTruthy()
  await categories.getByRole('link', { name: 'General' }).click()
  const completed = page.getByLabel('Completed downloads')
  const incomplete = page.getByLabel('Incomplete downloads')
  const stamp = Date.now().toString()
  const nextCompleted = (await completed.inputValue()).replace(/[^\\/]+$/, 'finished-' + stamp)
  const nextIncomplete = (await incomplete.inputValue()).replace(/[^\\/]+$/, 'partials-' + stamp)
  await completed.fill(nextCompleted)
  await incomplete.fill(nextIncomplete)
  await page.getByRole('button', { name: 'Save download folders' }).click()
  await expect(completed).toHaveValue(nextCompleted)
  await expect(incomplete).toHaveValue(nextIncomplete)
  await page.getByRole('link', { name: 'Manage shares' }).click()
  await expect(page.getByRole('heading', { name: 'Shared folders' })).toBeVisible()
  await page.getByRole('button', { name: 'Add folder' }).click()
  await expect(page.getByLabel('Folder path')).toBeVisible()
})

test('opens a conversation and sends a private demo message', async ({ page }, testInfo) => {
  await page.goto('/')
  await page.getByRole('link', { name: 'Chat', exact: true }).click()
  await page.getByLabel('New conversation').fill('needlecraft')
  await page.getByRole('button', { name: 'Open chat' }).click()
  const text = 'Hello from ' + testInfo.project.name
  await page.getByLabel('Message', { exact: true }).fill(text)
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  const log = page.getByRole('log')
  await expect(log.getByText(text, { exact: true })).toBeVisible()
  await expect(log.getByText('This is a simulated reply from the local demo.').last()).toBeVisible()
  await page.reload()
  await page.getByRole('button', { name: 'needlecraft' }).click()
  await expect(log.getByText(text, { exact: true })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(await page.evaluate(() => window.innerWidth))
})

test('paints weekly transfer hours and shows a closed schedule on Transfers', async ({ page }, testInfo) => {
  await page.goto('/#settings/transfers')
  const limits = page.getByRole('region', { name: 'Transfer limits' })
  const settings = page.getByRole('region', { name: 'Weekly schedule' })
  const categories = page.getByRole('navigation', { name: 'Settings categories' })
  const uploadRate = testInfo.project.name === 'Desktop' ? '400' : '700'
  await limits.getByLabel('Max upload speed').fill(uploadRate)
  await limits.getByLabel('Max peer connections').fill('24')
  await categories.getByRole('link', { name: 'Schedule' }).click()
  await expect(limits).toHaveCount(0)
  await settings.getByLabel('Time zone').fill('America/Toronto')
  await settings.getByRole('button', { name: 'Add nights', exact: false }).click()
  await expect(settings.getByRole('button', { name: 'Monday 22:00–23:00', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await settings.getByRole('button', { name: 'Add weekdays', exact: false }).click()
  const monday = settings.getByRole('button', { name: 'Monday 09:00–10:00', exact: true })
  await expect(monday).toHaveAttribute('aria-pressed', 'true')
  await expect(settings.getByRole('button', { name: 'Saturday 09:00–10:00', exact: true })).toHaveAttribute('aria-pressed', 'false')
  await settings.getByRole('button', { name: 'Pause', exact: true }).click()
  if (testInfo.project.name === 'Desktop') {
    await monday.scrollIntoViewIfNeeded()
    const start = (await monday.boundingBox())!
    const end = (await settings.getByRole('button', { name: 'Monday 11:00–12:00', exact: true }).boundingBox())!
    await page.mouse.move(start.x + start.width / 2, start.y + start.height / 2)
    await page.mouse.down()
    await page.mouse.move(end.x + end.width / 2, end.y + end.height / 2)
    await page.mouse.up()
    await expect(settings.getByRole('button', { name: 'Monday 10:00–11:00', exact: true })).toHaveAttribute('aria-pressed', 'false')
  } else {
    await monday.tap()
  }
  await expect(monday).toHaveAttribute('aria-pressed', 'false')
  await settings.getByRole('button', { name: 'Save schedule' }).click()
  await expect(page.getByRole('status').getByText('Schedule saved')).toBeVisible()
  const persisted = await (await page.request.get('/api/v1/settings/traffic')).json()
  expect(String(persisted.limits.max_upload_kib)).not.toBe(uploadRate)
  await categories.getByRole('link', { name: 'Transfers' }).click()
  await expect(limits.getByLabel('Max upload speed')).toHaveValue(uploadRate)
  await limits.getByRole('button', { name: 'Save transfer limits' }).click()
  await expect(page.getByRole('status').getByText('Transfer limits saved')).toBeVisible()
  await page.goBack()
  await expect(categories.getByRole('link', { name: 'Schedule' })).toHaveAttribute('aria-current', 'page')
  await page.reload()
  await expect(settings.getByLabel('Time zone')).toHaveValue('America/Toronto')
  await expect(settings.getByRole('button', { name: 'Monday 22:00–23:00', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(monday).toHaveAttribute('aria-pressed', 'false')
  await settings.getByRole('button', { name: 'Clear hours' }).click()
  await settings.getByLabel('Enable schedule').check()
  await settings.getByRole('button', { name: 'Save schedule' }).click()
  await expect(settings.getByText('Paused by schedule', { exact: true })).toBeVisible()
  await page.getByRole('navigation', { name: 'Main navigation' }).getByRole('link', { name: 'Transfers', exact: true }).click()
  await expect(page.getByText('Paused by weekly schedule', { exact: true })).toBeVisible()
  await page.getByRole('link', { name: 'Edit schedule' }).click()
  await expect(page).toHaveURL(/#settings\/schedule$/)
  await settings.getByLabel('Enable schedule').uncheck()
  await settings.getByRole('button', { name: 'Save schedule' }).click()
  await expect(page.getByRole('status').getByText('Schedule saved')).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(await page.evaluate(() => window.innerWidth))
})

test('tests and saves Lidarr without exposing the saved key', async ({ page }) => {
  const lidarr = createServer((req, res) => {
    if (req.headers['x-api-key'] !== 'browser-fixture-lidarr-key') {
      res.writeHead(401).end()
      return
    }
    res.setHeader('Content-Type', 'application/json')
    if (req.url === '/api/v1/system/status') res.end('{"version":"3.0-fixture"}')
    else res.writeHead(404).end('{}')
  }).listen(0, '127.0.0.1')
  await once(lidarr, 'listening')
  try {
    const address = lidarr.address()
    if (typeof address !== 'object' || address == null) throw new Error('could not bind Lidarr fixture')
    await page.goto('/#settings/lidarr')
    const settings = page.getByRole('region', { name: 'Lidarr', exact: true })
    const connection = settings.getByRole('region', { name: 'Connect to Lidarr (optional)' })
    const testConnection = connection.getByRole('button', { name: 'Test connection' })
    const save = settings.getByRole('button', { name: 'Save settings' })
    await expect(connection.getByLabel('Lidarr URL')).toBeVisible()
    await expect(settings.getByRole('region').first()).toHaveAccessibleName('Connect to Lidarr (optional)')
    await expect(settings.getByRole('button').last()).toHaveAccessibleName('Save settings')
    await page.getByLabel('Lidarr URL').fill('http://127.0.0.1:' + address.port)
    await page.getByLabel('Lidarr API key').fill('browser-fixture-lidarr-key')
    await expect(page.getByLabel('Download path in Lidarr')).toHaveCount(0)
    await expect(page.getByLabel('Library root')).toHaveCount(0)
    await testConnection.click()
    await expect(page.getByText('Connected · Lidarr 3.0-fixture')).toBeVisible()
    expect((await (await page.request.get('/api/v1/integrations/lidarr')).json()).key_saved).toBe(false)
    await save.click()
    await expect(page.getByRole('status').getByText('Lidarr settings saved')).toBeVisible()
    await page.reload()
    await expect(connection.getByLabel('Lidarr URL')).toBeVisible()
    await expect(page.getByText('Connection saved', { exact: true })).toBeVisible()
    await expect(page.getByLabel('Lidarr API key')).toHaveValue('')
    await page.getByRole('button', { name: 'Remove connection' }).click()
    await expect(page.getByRole('status').getByText('Lidarr connection removed')).toBeVisible()
  } finally {
    lidarr.close()
  }
})

test('enables and disables the Lidarr bridge from Settings', async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(navigator, 'clipboard', { value: undefined }))
  await page.goto('/#settings/lidarr')
  const enable = page.getByRole('checkbox', { name: 'Enable Lidarr bridge' })
  const save = page.getByRole('button', { name: 'Save settings' })
  await expect(enable).not.toBeChecked()
  await expect(save).toBeDisabled()
  await enable.check()
  expect((await (await page.request.get('/api/v1/integrations/lidarr')).json()).bridge.enabled).toBe(false)
  await expect(page.getByText('http://<host-here>:8842', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Copy SABnzbd API key' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Copy Newznab API key' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Copy Newznab API path' })).toBeVisible()
  await expect(page.getByText('Download link URL override', { exact: true })).toHaveCount(0)
  await expect(page.getByLabel('Lidarr URL')).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(await page.evaluate(() => window.innerWidth))
  await page.getByRole('button', { name: 'Copy Newznab API path' }).click()
  expect(await page.evaluate(() => window.getSelection()?.toString())).toBe('/integrations/lidarr/newznab/api')
  await page.getByLabel('Test artist').fill('Juniper Static')
  await page.getByLabel('Test album').fill('Night Atlas')
  await save.click()
  await expect(page.getByRole('status').getByText('Lidarr settings saved')).toBeVisible()

  await page.reload()
  await expect(enable).toBeChecked()
  await expect(page.getByLabel('Test album')).toHaveValue('Night Atlas')
  await enable.uncheck()
  await save.click()
  await expect(page.getByRole('status').getByText('Lidarr settings saved')).toBeVisible()
  await page.reload()
  await expect(enable).not.toBeChecked()
  await expect(page.getByRole('button', { name: 'Copy Newznab API path' })).toBeHidden()
})

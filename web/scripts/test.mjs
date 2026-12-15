import { spawn, spawnSync } from 'node:child_process'
import { once } from 'node:events'
import { mkdtempSync, rmSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../../', import.meta.url))
const tempRoot = resolve(tmpdir())
const directory = mkdtempSync(join(tempRoot, 'soulseekarr-browser-'))
const binary = join(directory, process.platform === 'win32' ? 'soulseekd.exe' : 'soulseekd')
let daemon
try {
  const build = spawnSync('go', ['build', '-o', binary, './cmd/soulseekd'], { cwd: root, stdio: 'inherit', windowsHide: true })
  if (build.status !== 0) throw new Error('Could not build the daemon for browser tests.')

  const portFinder = createServer().listen(0, '127.0.0.1')
  await once(portFinder, 'listening')
  const addr = '127.0.0.1:' + portFinder.address().port
  const closed = once(portFinder, 'close')
  portFinder.close()
  await closed
  const base = 'http://' + addr
  daemon = spawn(binary, ['--demo', '--listen', addr], { cwd: directory, stdio: 'inherit', windowsHide: true })
  const done = once(daemon, 'exit')
  let ready = false
  for (let i = 0; i < 120 && !ready && daemon.exitCode === null; i++) {
    try { ready = (await fetch(base + '/healthz', { signal: AbortSignal.timeout(500) })).ok } catch {}
    if (!ready) await new Promise(resolve => setTimeout(resolve, 125))
  }
  if (!ready) throw new Error('The demo daemon did not open its health endpoint.')
  const runner = fileURLToPath(new URL('../node_modules/@playwright/test/cli.js', import.meta.url))
  const tests = spawn(process.execPath, [runner, 'test', ...process.argv.slice(2)], {
    cwd: fileURLToPath(new URL('../', import.meta.url)), stdio: 'inherit', windowsHide: true,
    env: { ...process.env, SOULSEEKARR_TEST_URL: base },
  })
  const [code] = await once(tests, 'exit')
  process.exitCode = code ?? 1
  if (daemon.exitCode === null) daemon.kill()
  await done
} finally {
  if (daemon?.exitCode === null) daemon.kill()
  if (dirname(resolve(directory)) !== tempRoot) throw new Error('Unexpected browser test directory')
  rmSync(directory, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
}

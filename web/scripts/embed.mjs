import { cpSync, mkdirSync, rmSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

const dist = fileURLToPath(new URL('../dist/', import.meta.url))
const target = fileURLToPath(new URL('../assets/build/', import.meta.url))
mkdirSync(target, { recursive: true })
cpSync(dist, target, { recursive: true })
const assets = new URL('../assets/build/assets/', import.meta.url)
const { readdirSync, readFileSync } = await import('node:fs')
const index = readFileSync(new URL('../assets/build/index.html', import.meta.url), 'utf8')
for (const name of readdirSync(assets)) {
  if (!index.includes('/assets/' + name)) rmSync(new URL(name, assets))
}

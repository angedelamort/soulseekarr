<script lang="ts">
  import { tick } from 'svelte'
  import Icon from './Icon.svelte'
  import { api } from './model'
  import type { ChatMessage, Conversation, Status } from './model'

  let { status, revision, showError }: { status?: Status; revision: number; showError: (e: unknown) => void } = $props()
  let conversations = $state<Conversation[]>([])
  let messages = $state<ChatMessage[]>([])
  let peer = $state('')
  let username = $state('')
  let draft = $state('')
  let sending = $state(false)
  let loading = $state(false)
  let sendError = $state('')
  let log = $state<HTMLDivElement>()
  let composer = $state<HTMLInputElement>()
  let request = 0
  const time = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' })
  let demo = $derived(status?.session.state === 'demo')
  let connected = $derived(demo || status?.session.state === 'connected')

  $effect(() => {
    revision
    void refresh(peer)
  })

  async function refresh(target: string) {
    const current = ++request
    try {
      const [list, history] = await Promise.all([
        api<Conversation[]>('/chat'),
        target ? api<ChatMessage[]>('/chat/messages?peer=' + encodeURIComponent(target)) : Promise.resolve([]),
      ])
      if (current !== request) return
      const atBottom = !log || log.scrollHeight - log.scrollTop - log.clientHeight < 72
      conversations = list
      messages = history
      loading = false
      if (atBottom) {
        await tick()
        if (current === request && log) log.scrollTop = log.scrollHeight
      }
      const latest = history.at(-1)
      if (current === request && latest && history.some(m => m.unread)) {
        await api('/chat/read', 'PUT', { peer: target, through: latest.id })
      }
    } catch (e) {
      if (current === request) { loading = false; showError(e) }
    }
  }

  async function open(name: string) {
    if (name && name !== peer) {
      peer = name
      draft = ''; sendError = ''; messages = []; loading = true
    }
    await tick()
    composer?.focus()
  }

  async function send() {
    if (!connected || sending || !draft.trim()) return
    const target = peer, text = draft
    sending = true; sendError = ''
    try {
      await api('/chat', 'POST', { peer: target, text })
      if (peer === target && draft === text) draft = ''
      await refresh(peer)
      if (peer === target && log) log.scrollTop = log.scrollHeight
    } catch (e) {
      if (peer === target) sendError = e instanceof Error ? e.message : 'Could not send the message.'
    } finally { sending = false }
  }
</script>

<div class="panel chat-layout">
  <aside class="chat-sidebar" aria-label="Conversations">
    <form class="stack" onsubmit={(e) => { e.preventDefault(); void open(username.trim()); username = '' }}>
      <label>New conversation<input bind:value={username} placeholder="Soulseek username" required maxlength="64" /></label>
      <button class="align-start"><Icon name="plus" size={16} />Open chat</button>
    </form>
    <div class="chat-people">
      {#each conversations as item (item.peer)}
        <button class:active={item.peer === peer} aria-pressed={item.peer === peer} onclick={() => open(item.peer)}>
          <span>{item.peer}</span>{#if item.unread}<small class="tab-count" aria-label={item.unread + ' unread messages'}>{item.unread}</small>{/if}
        </button>
      {:else}
        <p class="muted">No conversations yet.</p>
      {/each}
    </div>
  </aside>
  <section class="chat-main" aria-label={peer ? 'Conversation with ' + peer : 'Private chat'}>
    <header class="chat-heading row spread wrap">
      <h2>{peer || 'Private messages'}</h2>
      <span class:positive={connected} class="muted">{demo ? 'Demo chat' : connected ? 'Connected' : 'Soulseek offline'}</span>
    </header>
    {#if peer}
      <div class="chat-log" role="log" aria-label="Messages" bind:this={log}>
        {#each messages as message (message.id)}
          <div class="chat-message">
            <time datetime={message.sent_at} title={new Date(message.sent_at).toLocaleString()}>{time.format(new Date(message.sent_at))}</time>
            <strong class:chat-self={message.outgoing}>{message.outgoing ? status?.session.username || 'You' : peer}</strong>
            <span>{message.text}</span>
          </div>
        {:else}
          <p class="muted">{loading ? 'Loading messages…' : 'Start the conversation below.'}</p>
        {/each}
      </div>
      <form class="chat-compose" onsubmit={(e) => { e.preventDefault(); void send() }}>
        {#if sendError}<p class="warning" role="alert">{sendError}</p>{/if}
        <label class="sr-only" for="chat-message">Message</label>
        <input id="chat-message" bind:this={composer} bind:value={draft} placeholder={connected ? 'Write a message' : 'Connect to Soulseek to send'} maxlength="2048" disabled={!connected} autocomplete="off" />
        <button class="primary" disabled={!connected || sending || !draft.trim()}>Send</button>
      </form>
    {:else}
      <div class="empty chat-empty">
        <span class="empty-icon"><Icon name="Chat" size={24} /></span>
        <p>{demo ? 'Try a chat with needlecraft for a simulated reply.' : 'Enter a Soulseek username or choose a conversation.'}</p>
      </div>
    {/if}
  </section>
</div>

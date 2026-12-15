<script lang="ts">
  let { name, size = 20 }: { name: string; size?: number } = $props()
  const paths: Record<string, string> = {
    Search: 'M21 21l-4.4-4.4M19 11a8 8 0 1 1-16 0 8 8 0 0 1 16 0Z',
    Transfers: 'M12 3v13m-5-5 5 5 5-5M4 17v4h16v-4',
    Shares: 'M3 6h6l2 2h10v12H3z',
    Chat: 'M21 4H3v13h5v4l5-4h8zM7 9h10m-10 4h7',
    Settings: 'M4 6h16M4 12h16M4 18h16M8 3v6m8 0v6m-6 0v6',
    bell: 'M18 8a6 6 0 0 0-12 0v6l-2 3h16l-2-3V8m-8 12a2 2 0 0 0 4 0',
    mark: 'M3 13v-2m4 5V8m5 12V4m5 12V8m4 5v-2',
    chevron: 'm9 5 7 7-7 7',
    close: 'm6 6 12 12M6 18 18 6',
    check: 'm5 12 4 4L19 6',
    back: 'm12 5-7 7 7 7m-7-7h15',
    file: 'M6 3h8l4 4v14H6zm8 0v5h4',
    refresh: 'M20 11a8 8 0 1 0-2 6m2-11v5h-5',
    plus: 'M5 12h14m-7-7v14',
  }
</script>
<svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d={paths[name] || paths.file}/></svg>

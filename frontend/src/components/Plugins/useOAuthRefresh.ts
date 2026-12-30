import { watch, type Ref } from 'vue'
import { fetchMcpStatuses } from '../../services/mcp'
import { api, type Catalog } from '../../services/plugins'

export function useOAuthRefresh(catalog: Ref<Catalog>, busy: Ref<boolean>) {
  watch(catalog, (snapshot, _, cleanup) => {
    const waiting = new Set<number>()
    for (const p of snapshot.plugins)
      for (const r of p.resources) if (r.checkingServer) waiting.add(r.checkingServer)
    if (!waiting.size) return
    let stopped = false
    let timer: ReturnType<typeof setTimeout>
    let attempts = 0
    cleanup(() => {
      stopped = true
      clearTimeout(timer)
    })
    const poll = async () => {
      try {
        if (!busy.value) {
          const statuses = await fetchMcpStatuses()
          if (stopped) return
          if (statuses.some((s) => waiting.has(s.serverId) && s.state !== 'connecting' && s.state !== 'disabled')) {
            const next = await api.List()
            if (!stopped && !busy.value && catalog.value === snapshot) {
              catalog.value = next
              return
            }
          }
        }
      } catch {
        if (stopped) return
      }
      if (stopped) return
      if (++attempts < 20) {
        timer = setTimeout(poll, 1000)
      } else {
        for (const p of snapshot.plugins)
          for (const r of p.resources) delete r.checkingServer
      }
    }
    timer = setTimeout(poll, 500)
  })
}

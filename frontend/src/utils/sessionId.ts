// Claude Code 的 metadata.user_id 可能包含 JSON 或旧版 user_<hash>_account__session_<uuid>。
// 提取的会话 ID 仅供展示，绑定、解绑和追踪都用原值。
const claudeSessionMarker = '_session_'

export const displaySessionId = (sessionId: string): string => {
  if (!sessionId) return ''

  const trimmed = sessionId.trim()
  if (trimmed.startsWith('{')) {
    try {
      const metadata = JSON.parse(trimmed) as { session_id?: unknown } | null
      if (typeof metadata?.session_id === 'string' && metadata.session_id) {
        return metadata.session_id
      }
    } catch {
      // 非 JSON 的历史数据继续按旧字符串格式处理。
    }
  }

  const markerIndex = sessionId.lastIndexOf(claudeSessionMarker)
  return markerIndex >= 0 ? sessionId.slice(markerIndex + claudeSessionMarker.length) : sessionId
}

export const shortSessionId = (sessionId: string): string => {
  const readable = displaySessionId(sessionId)
  return readable.length <= 8 ? readable : readable.slice(0, 8)
}

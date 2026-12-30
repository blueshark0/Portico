import { ListByPlatform, ListRecent, Unbind } from '../../bindings/portico/internal/interfaces/wails/sessionfacade'
import { ListSessionRequestLogs } from '../../bindings/portico/internal/interfaces/wails/observabilityfacade'
import type { SessionSummary } from '../../bindings/portico/internal/interfaces/wails/models'
import type { RequestLog } from './logs'

// 保留原有绑定类型名，供会话列表同时读取绑定信息和汇总用量。
export type SessionBinding = SessionSummary

export const fetchRecentSessions = (limit = 5) => ListRecent(limit)

export const fetchPlatformSessions = async (platform: string): Promise<SessionBinding[]> => {
  return ListByPlatform(platform)
}

export const unbindSession = async (platform: string, sessionId: string): Promise<void> => {
  await Unbind(platform, sessionId)
}

export const fetchSessionRequestLogs = async (platform: string, sessionId: string): Promise<RequestLog[]> => {
  if (!platform.trim() || !sessionId.trim()) return []
  return ListSessionRequestLogs(platform, sessionId)
}

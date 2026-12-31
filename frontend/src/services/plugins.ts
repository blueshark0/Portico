export * as api from '../../bindings/portico/internal/interfaces/wails/pluginsfacade'
export {
  Catalog,
  LocalScan,
  RemovalReview,
  Document,
  Draft,
  Import,
  OAuthClient,
  ServerSettings,
  ServerOverride,
  SettingEntry,
  Plugin,
  Resource,
  Preview,
} from '../../bindings/portico/internal/plugins/models'
export { Clients, Input, Instructions } from './skills'
export const clients = ['claude', 'codex'] as const
export type Client = (typeof clients)[number]
export const label = { claude: 'Claude Code', codex: 'Codex' }

import {
  Catalog,
  Document,
  Draft,
  Import,
  Input,
  OAuthClient,
  Plugin,
  Preview,
  Resource,
  ServerSettings,
  ServerOverride,
  clients,
  type Instructions,
} from '../services/plugins'
import { AuthType, McpServer, ServerType } from '../services/mcp'
const catalog = new Catalog()
const drafts = new Map<string, Draft>()
let serial = 0
const id = () => String(++serial)
const find = (key: string) => catalog.plugins.find((p) => p.id === key)!
const clone = <T>(data: T): T => JSON.parse(JSON.stringify(data))
function result(focus = '') {
  for (const p of catalog.plugins)
    for (const r of p.resources)
      for (const c of clients) r.status[c] = r.selected && p.enabled ? 'pending' : 'off'
  return clone({ ...catalog, focus })
}
function nameFor(name: string, key = '') {
  if (!name.trim()) throw new Error('empty_name')
  if (catalog.plugins.some((p) => p.id !== key && p.name === name.trim())) throw new Error('duplicate_name')
  return name.trim()
}
function resource(v: Draft, origin = 'custom') {
  const name = v.server?.name || v.source.match(/^name: (.+)$/m)?.[1]?.replaceAll('"', '') || 'demo'
  const r = new Resource({
    id: v.resourceId || id(),
    title: v.title || name,
    kind: v.server ? 'mcp' : 'skill',
    origin,
    name,
    selected: v.selected,
    oauthState: v.server?.authType === AuthType.AuthTypeOAuth ? 'needs_auth' : undefined,
    oauthClient: origin === 'source' && v.server ? new OAuthClient() : undefined,
    files: v.server ? [] : ['SKILL.md', ...Object.keys(v.assets || {})],
  })
  drafts.set(r.id, clone({ ...v, resourceId: r.id }))
  return r
}
function save(key: string, name: string, v: Draft) {
  const p = key ? find(key) : new Plugin({ id: id(), name: nameFor(name), kind: 'custom' })
  if (!key) catalog.plugins.push(p)
  const r = resource(v, p.resources.find((item) => item.id === v.resourceId)?.origin || (p.kind === 'custom' ? 'custom' : 'personal'))
  p.resources = [...p.resources.filter((item) => item.id !== r.id), r]
  if (!key) p.enabled = r.selected
  return result(p.id)
}
for (const [name, repo, server, skill] of [
  ['Figma', 'figma/mcp-server-guide', 'figma', 'figma-design-to-code'],
  ['Notion', 'makenotion/claude-code-notion-plugin', 'notion', 'notion-meeting-prep'],
  ['飞书', 'larksuite/cli', '', 'lark-doc'],
  ['TAPD', '', 'tapd', ''],
  ['Bitbucket', '', 'bitbucket', ''],
  ['研发周报', '', '', 'weekly-report'],
  ['PR 需求核对', '', '', 'pr-review'],
]) {
  const selected = true
  const p = new Plugin({
    id: id(),
    name,
    kind: repo ? 'official' : 'custom',
    source: new Input({ location: repo ? 'https://github.com/' + repo : '' }),
    enabled: selected,
  })
  catalog.plugins.push(p)
  const origin = repo ? 'source' : 'custom'
  if (server)
    p.resources.push(
      resource(
        new Draft({
          title: name,
          server: new McpServer({
            name: server,
            type: ServerType.ServerTypeHTTP,
            url: repo ? 'https://mcp.' + server + '.com/mcp' : 'https://example.org/mcp',
            authType: repo ? AuthType.AuthTypeOAuth : AuthType.AuthTypeNone,
          }),
          selected,
        }),
        origin,
      ),
    )
  if (skill)
    p.resources.push(
      resource(
        new Draft({
          title: repo ? skill : name,
          source: '---\nname: ' + skill + '\ndescription: demo\n---\nDemo',
          selected,
        }),
        origin,
      ),
    )
}
const officialExamples = catalog.plugins.filter((p) => p.kind === 'official').map(clone)
let pending: Preview
const demoLogin = 'https://example.com/oauth/authorize?demo=1'
const grants = new Map<string, string>()
function updateClient(p: Plugin, rid: string, client: OAuthClient, secret: string, clear: boolean) {
  const r = p.resources.find((item) => item.id === rid)!
  const old = r.oauthClient
  const hasSecret = !clear && (!!secret || (!!old?.hasSecret && old.clientId === client.clientId))
  r.oauthClient = new OAuthClient({ ...client, hasSecret })
  if (r.oauthState === 'authorized') r.oauthState = 'needs_auth'
  for (const [ref, target] of grants) if (target === rid) grants.delete(ref)
  return clone(r.oauthClient)
}
const overrides = new Map<string, ServerOverride>()
export const pluginHandlers = {
  542067897: (key: string, rid: string) => {
    const r = find(key).resources.find((item) => item.id === rid)!
    const server = drafts.get(rid)?.server
    const http = !r.endpoint.startsWith('stdio')
    return new ServerSettings({
      http, target: http ? server?.url || 'https://example.org/mcp' : 'npx',
      args: http ? [] : [r.name + '-mcp@1.17.0'], timeout: 30, auth: http ? 'auto' : '',
      local: clone(overrides.get(rid) || new ServerOverride()),
    })
  },
  1414181359: (key: string, rid: string, data: ServerSettings) => {
    const r = find(key).resources.find((item) => item.id === rid)!
    const local = clone(data.local)
    local.entries = local.entries.map((e) => ({ ...e, value: '', keep: !e.remove }))
    overrides.set(rid, local)
    r.customized = !!(local.target || local.argsMode || local.auth || local.entries.length || local.timeout)
    r.oauthState = local.auth === 'oauth' ? 'needs_auth' : undefined
    return result(key)
  },
  2121325142: () => ({ success: true, toolCount: 2, durationMs: 40 }),
  2677459157: (token: string, rid: string, client: OAuthClient, secret: string, clear: boolean) => {
    if (token !== pending.token) throw Error('stale')
    return updateClient(pending.plugin, rid, client, secret, clear)
  },
  3199809074: (key: string, rid: string, client: OAuthClient, secret: string, clear: boolean) => {
    updateClient(find(key), rid, client, secret, clear)
    return result(key)
  },
  2430703267: (token: string, rid: string) => {
    if (token !== pending.token) throw Error('stale')
    const server = pending.plugin.resources.find((r) => r.id === rid)
    if (!server || server.kind !== 'mcp') return false
    server.oauthState = 'needs_auth'
    return true
  },
  419403486: (token: string, rid: string) => {
    if (token !== pending.token) throw Error('stale')
    const ref = id()
    grants.set(ref, rid)
    return { ref, url: demoLogin }
  },
  732720717: (ref: string) => (grants.has(ref) ? 'authorized' : 'failed'),
  2586173386: (ref: string) => grants.delete(ref),
  86949361: (key: string, rid: string) => {
    find(key).resources.find((r) => r.id === rid)!.oauthState = 'authorized'
    return demoLogin
  },
  1249668281: (_: string, rid: string) => drafts.get(rid)?.source || drafts.get(rid)?.server?.url || '',
  2371824869: () => [],
  3765945112: () => ({}),
  1821427431: () => result(),
  2277188682: save,
  1123513514: (_: string, rid: string) => clone(drafts.get(rid)),
  2828616277: (key: string, name: string) => {
    find(key).name = nameFor(name, key)
    return result(key)
  },
  1214059795: (key: string, archived: boolean) => {
    find(key).archived = archived
    return result(key)
  },
  65946997: (changes: Record<string, boolean>) => {
    const ids = Object.keys(changes)
    for (const key of ids) find(key).enabled = changes[key]
    return result(ids.length === 1 ? ids[0] : '')
  },
  3890135679: (key: string, rid: string, on: boolean) => {
    const p = find(key)
    if (rid) {
      const item = p.resources.find((r) => r.id === rid)!
      item.selected = on
      const draft = drafts.get(rid)
      if (draft) draft.selected = on
    } else p.enabled = on
    return result(key)
  },
  870862487: (key: string, rid: string, on: boolean) => {
    const p = find(key)
    if (rid) delete p.resources.find((r) => r.id === rid)!.pending
    else delete p.pending
    return pluginHandlers[3890135679](key, rid, on)
  },
  2216731935: () => result(),
  3985477178: (v: Document, raw: boolean) => {
    if (raw)
      return new Document({
        raw: v.raw,
        name: v.raw.match(/^name: (.+)$/m)?.[1],
        description: v.raw.match(/^description: (.+)$/m)?.[1],
        body: v.raw.split('\n---\n').slice(1).join('\n---\n'),
      })
    return { ...v, raw: '---\nname: ' + v.name + '\ndescription: ' + v.description + '\n---\n' + v.body }
  },
  256548714: (v: Instructions) => {
    catalog.instructions = clone(v)
    for (const c of clients) if (v.clients[c]) catalog.sections[c] = v.text
  },
  2959309831: (key: string) => ({ directory: '~/.portico/plugins/' + key + '/skills', token: key, items: [] }),
  1998339731: (key: string) => result(key),
  3567886305: (key: string) => ({
    token: key,
    personal: find(key).resources.filter((r) => r.origin === 'personal').map((r) => r.name),
    modified: [],
    unregistered: [],
  }),
  1625398179: (key: string, rid: string) => {
    const p = find(key)
    if (!rid && p.resources.some((r) => r.origin === 'personal')) throw new Error('personal_skills')
    p.resources = rid ? p.resources.filter((r) => r.id !== rid) : []
    if (!p.resources.length) catalog.plugins = catalog.plugins.filter((q) => q.id !== key)
    return result(p.resources.length ? p.id : '')
  },
  3265607913: (v: Import) => {
    const p = v.updateId
      ? clone(find(v.updateId))
      : new Plugin({
          id: id(),
          name: v.name || 'Demo',
          kind: v.source.kind === 'manual' ? 'custom' : 'third',
          source: v.source,
          resources: v.items.length
            ? v.items.map((item) => resource(item))
            : [
                resource(
                  new Draft({ title: 'Demo', source: '---\nname: demo\ndescription: Demo\n---\nDemo' }),
                  'source',
                ),
              ],
        })
    if (!v.updateId && v.source.kind === 'github') {
      const repo = v.source.location.replace(/\.git$/, '').replace(/^https:\/\/github.com\//, '')
      const sample = officialExamples.find((item) => item.source.location === 'https://github.com/' + repo)
      if (sample) {
        p.kind = 'official'
        p.name = sample.name + ' Demo'
        p.resources = sample.resources.map((r) =>
          new Resource({ ...r, id: id(), selected: false, oauthState: r.kind === 'mcp' ? 'auto' : undefined }),
        )
      }
    }
    const chrome = v.source.kind === 'github' && !v.source.subdir &&
      v.source.location.toLowerCase().replace(/^https:\/\/github.com\//, '').replace(/\.git$/, '') === 'chromedevtools/chrome-devtools-mcp'
    if (chrome) {
      p.kind = 'official'
      p.name = 'chrome-devtools-mcp Demo'
      p.resources = [new Resource({ id: id(), name: 'chrome-devtools', title: 'chrome-devtools', kind: 'mcp', origin: 'source', endpoint: 'stdio · npx' })]
    }
    grants.clear()
    for (const r of p.resources) r.change = v.updateId ? 'same' : 'add'
    pending = new Preview({ plugin: p, token: id(), update: !!v.updateId })
    if (chrome) {
      pending.serverChoices = [{
        name: 'chrome-devtools',
        selected: '',
        options: clients.map((client) => ({ client, endpoint: 'stdio · npx', needsPluginData: client === 'claude' })),
      }]
    }
    return clone(pending)
  },
  1747342775: (token: string, selected: Record<string, string>) => {
    if (token !== pending.token || !pending.serverChoices) throw Error('stale')
    if (pending.serverChoices.some((choice) => !choice.options.some((opt) => opt.client === selected[choice.name]))) {
      throw Error('invalid_server_choice')
    }
    delete pending.serverChoices
    pending.token = id()
    return clone(pending)
  },
  967503377: (_: string, name: string, choices: Record<string, boolean>) => {
    const p = pending.plugin
    if (!pending.update) {
      p.name = nameFor(name)
      for (const r of p.resources) {
        r.selected = choices[r.id]
        if (r.oauthState === 'auto') delete r.oauthState
        if (r.selected && [...grants.values()].includes(r.id)) r.oauthState = 'authorized'
      }
      grants.clear()
      p.enabled = p.resources.some((r) => r.selected)
      catalog.plugins.push(p)
    }
    return result(p.id)
  },
}

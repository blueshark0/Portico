// 仅供 Vite 单独预览。示例数据留在内存中，不读取仓库或客户端文件。
import {
  Catalog,
  Clients,
  Document,
  Draft,
  Import,
  Input,
  Plugin,
  Preview,
  Resource,
  clients,
  type Client,
  type Instructions,
} from '../services/plugins'
import { McpServer, ServerType } from '../services/mcp'
const catalog = new Catalog()
const drafts = new Map<string, Draft>()
let serial = 0
const id = () => String(++serial)
const find = (key: string) => catalog.plugins.find((p) => p.id === key)!
const clone = <T>(data: T): T => JSON.parse(JSON.stringify(data))
function result(focus = '') {
  for (const p of catalog.plugins)
    for (const r of p.resources)
      for (const c of clients) r.status[c] = r.selected[c] && p.enabled[c] ? 'pending' : 'off'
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
    selected: clone(v.clients),
    files: v.server ? [] : ['SKILL.md', ...Object.keys(v.assets || {})],
  })
  drafts.set(r.id, clone({ ...v, resourceId: r.id }))
  return r
}
function save(key: string, name: string, v: Draft) {
  const p = key ? find(key) : new Plugin({ id: id(), name: nameFor(name), kind: 'custom' })
  if (!key) catalog.plugins.push(p)
  const paused = clients.filter((c) => !p.enabled[c] && p.resources.some((r) => r.selected[c]))
  const r = resource(v, p.kind === 'custom' ? 'custom' : 'personal')
  p.resources = [...p.resources.filter((item) => item.id !== r.id), r]
  for (const c of clients) p.enabled[c] = !paused.includes(c) && p.resources.some((item) => item.selected[c])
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
  const selected = new Clients({ claude: true, codex: name !== 'Figma' })
  const p = new Plugin({
    id: id(),
    name,
    kind: repo ? 'official' : 'custom',
    source: new Input({ location: repo ? 'https://github.com/' + repo : '' }),
    enabled: clone(selected),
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
            url: 'https://example.org/mcp',
          }),
          clients: selected,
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
          clients: selected,
        }),
        origin,
      ),
    )
}
let pending: Preview
export const pluginHandlers = {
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
  3890135679: (key: string, rid: string, c: Client, on: boolean) => {
    const p = find(key)
    if (rid) p.resources.find((r) => r.id === rid)!.selected[c] = on
    p.enabled[c] = rid ? p.resources.some((r) => r.selected[c]) : on
    return result(key)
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
  1625398179: (key: string, rid: string, name: string) => {
    const p = find(key)
    if (rid) p.resources = p.resources.filter((r) => r.id !== rid)
    else {
      p.resources = p.resources.filter((r) => r.origin === 'personal')
      if (p.resources.length) {
        nameFor(name)
        p.id = id()
        for (const r of p.resources) r.origin = 'custom'
      }
      p.name = name
      p.kind = 'custom'
      p.source = new Input()
    }
    if (!p.resources.length) catalog.plugins = catalog.plugins.filter((q) => q.id !== key)
    return result(p.resources.length ? key : '')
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
    for (const r of p.resources) r.change = v.updateId ? 'same' : 'add'
    pending = new Preview({ plugin: p, token: id(), update: !!v.updateId })
    return clone(pending)
  },
  967503377: (_: string, name: string, choices: Record<string, Clients>) => {
    const p = pending.plugin
    if (!pending.update) {
      p.name = nameFor(name)
      for (const r of p.resources) r.selected = choices[r.id]
      for (const c of clients) p.enabled[c] = p.resources.some((r) => r.selected[c])
      catalog.plugins.push(p)
    }
    return result(p.id)
  },
}

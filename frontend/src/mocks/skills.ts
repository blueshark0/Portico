// 浏览器预览只在内存中保存演示记录，不读取本地仓库。
import { Catalog, Clients, type Draft, type Input, type Source } from '../services/skills'
const data = new Catalog()
let pending: Source | undefined
const snapshots = new Map<string, Source>()
const contents = new Map<string, string>()
const both = () => new Clients({ claude: true, codex: true })
const demo = (options: Input, id: string): Source => ({
  ...options,
  id,
  kind: options.kind === 'local' ? 'clone' : options.kind,
  remote: 'https://github.com/example/toolkit.git',
  branch: options.branch || 'main',
  revision: '9e5c75b',
  markets: ['.claude-plugin/marketplace.json', '.agents/plugins/marketplace.json'],
  checked: Math.floor(Date.now() / 1000),
  available: false,
  problem: '',
  skills: ['branch-naming', 'notion-session-handoff'].map((name, i) => ({
    name,
    title: name,
    plugin: i ? 'session-handoff' : 'dev-workflow',
    version: '0.1.0',
    files: ['SKILL.md'],
    description: i ? 'Save the current session to Notion.' : 'Name a branch using project conventions.',
    digest: name,
    clients: both(),
    supported: both(),
    follow: false,
  })),
})
function upsert(src: Source) {
  data.sources = [src, ...data.sources.filter((v) => v.id !== src.id)]
}
export const skillHandlers = {
  2744191991: () => {
    data.synced = {}
    for (const { skills } of data.sources)
      for (const sk of skills)
        for (const c of ['claude', 'codex'] as const)
          if (sk.clients[c]) data.synced[c + '/' + sk.name] = sk.digest
    data.backups = [...snapshots.keys()]
    return JSON.parse(JSON.stringify(data))
  },
  2838416297: () => '/demo/workspace/toolkit',
  3345428953: (input: Input, id: string, restore: boolean) => {
    const existing = data.sources.find((v) => v.id === id)
    pending = existing
      ? structuredClone(restore ? snapshots.get(id)! : existing)
      : demo(input, crypto.randomUUID())
    if (existing && !restore) {
      pending.revision = 'b42c8d1'
      pending.skills[0].version = '0.1.1'
    }
    return {
      token: pending.id,
      source: structuredClone(pending),
      changed: existing?.revision !== pending.revision,
      fastForward: !!existing && !restore && pending.kind === 'clone',
      diff: 'branch-naming / SKILL.md\n- Check branch format\n+ Check branch format and remote names',
    }
  },
  1850534881: (id: string, targets: Record<string, Clients>) => {
    const existing = data.sources.find((v) => v.id === id)
    if (existing) snapshots.set(id, existing)
    for (const sk of pending!.skills) sk.clients = { ...targets[sk.name] }
    upsert(pending!)
  },
  1686812097: (
    id: string,
    targets: Record<string, Clients>,
    follow: Record<string, boolean>,
    daily: boolean,
  ) => {
    const src = data.sources.find((v) => v.id === id)!
    src.daily = daily
    for (const sk of src.skills) {
      if (targets[sk.name]) sk.clients = { ...targets[sk.name] }
      sk.follow = follow[sk.name] ?? sk.follow
    }
  },
  2964332659: (id: string) => {
    data.sources = data.sources.filter((v) => v.id !== id)
    snapshots.delete(id)
  },
  960779567: (v: Catalog['instructions']) => {
    data.instructions = JSON.parse(JSON.stringify(v))
  },
  3975124137: (v: Draft) => {
    const id = v.id || crypto.randomUUID()
    const src = demo({ kind: 'manual', location: v.title, subdir: '', branch: '', daily: false }, id)
    src.skills = [
      {
        name: v.name,
        title: v.title || v.name,
        description: v.description,
        digest: id,
        plugin: '',
        version: '',
        files: v.template ? ['SKILL.md', 'template.md'] : ['SKILL.md'],
        clients: { ...v.clients },
        supported: both(),
        follow: v.follow,
      },
    ]
    contents.set(id + '/SKILL.md', v.body)
    contents.set(id + '/template.md', v.template)
    upsert(src)
  },
  331658625: (id: string, name: string, path: string) => contents.get(id + '/' + path) || name,
  4058306440: () => null,
}

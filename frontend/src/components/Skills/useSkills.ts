import { computed, ref, reactive, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  skills,
  Catalog,
  Input,
  Draft,
  Clients,
  Instructions,
  type Preview,
  type Skill,
  type Source,
} from '../../services/skills'
import { getErrorMessage } from '../../utils/errors'
import { showToast } from '../../utils/toast'

export const clients = ['claude', 'codex'] as const
export type Client = (typeof clients)[number]
export const labels = { claude: 'Claude Code', codex: 'Codex' }
export type Screen =
  | 'library'
  | 'rules'
  | 'sync'
  | 'sources'
  | 'add'
  | 'select'
  | 'update'
  | 'editor'
  | 'manage'
export const titleOf = (src: Source) =>
  src.kind === 'manual'
    ? src.location
    : src.location
        .replace(/\.git$/, '')
        .split(/[/:\\]/)
        .filter(Boolean)
        .at(-1) || src.location
export function useSkills() {
  const { t, te } = useI18n()
  const screen = ref<Screen>('library'),
    catalog = ref(new Catalog()),
    busy = ref(false),
    error = ref('')
  const input = ref(new Input({ kind: 'github', daily: true })),
    preview = ref<Preview>(),
    sourceId = ref(''),
    restore = ref(false)
  const draft = ref(new Draft()),
    rules = ref(new Instructions()),
    viewFile = ref(''),
    content = ref('')
  const selected = ref(''),
    query = ref(''),
    client = ref(''),
    status = ref('')
  const current = computed(() => catalog.value.sources.find((s) => s.id === sourceId.value))
  const rows = computed(() =>
    catalog.value.sources.flatMap((src) =>
      src.skills.map((skill) => ({ src, skill, key: src.id + '/' + skill.name })),
    ),
  )
  const matches = computed(() =>
    rows.value.filter(({ src, skill }) => {
      const haystack = [skill.name, skill.title, skill.description, skill.plugin, src.location]
        .join(' ')
        .toLowerCase()
      return (
        haystack.includes(query.value.trim().toLowerCase()) &&
        (!client.value || skill.clients[client.value as Client]) &&
        (!status.value || clients.some((c) => skill.clients[c]) === (status.value === 'on'))
      )
    }),
  )
  const active = computed(() => matches.value.find((r) => r.key === selected.value) ?? matches.value[0])
  const targets = ref<Record<string, Clients>>({})
  const groups = computed(() => {
    const source = screen.value === 'manage' ? current.value : preview.value?.source
    const groups = new Map<string, Skill[]>()
    for (const sk of source?.skills ?? []) {
      const key = sk.plugin || sk.name
      const list = groups.get(key) ?? []
      list.push(sk)
      groups.set(key, list)
    }
    return [...groups.entries()]
  })
  const choose = (source: Source) => {
    targets.value = Object.fromEntries(source.skills.map((sk) => [sk.name, { ...sk.clients }]))
  }
  function go(next: Screen) {
    screen.value = next
    error.value = ''
    if (next === 'rules')
      rules.value = new Instructions({
        text: catalog.value.instructions.text,
        clients: { ...catalog.value.instructions.clients },
      })
  }
  function message(msg: string) {
    const key = msg.split(': ').at(-1) ?? ''
    if (/^[a-z_]+$/.test(key) && te('skills.' + key)) return t('skills.' + key)
    if (/git (clone|fetch):/.test(msg)) return t('skills.gitError') + ' ' + msg
    return msg
  }
  async function run(fn: () => Promise<void>) {
    if (busy.value) return
    busy.value = true
    error.value = ''
    try {
      await fn()
    } catch (e) {
      const msg = getErrorMessage(e, t('skills.failed'))
      error.value = message(msg)
    } finally {
      busy.value = false
    }
  }
  async function refresh() {
    catalog.value = await skills.List()
  }
  onMounted(() => run(refresh))
  function commit(fn: () => Promise<void>, next?: Screen) {
    return run(async () => {
      await fn()
      await refresh()
      if (next) go(next)
      if (Object.keys(catalog.value.issues).length) error.value = t('skills.syncWarning')
      else if (next) showToast(t('skills.saved'))
    })
  }
  function add(kind = 'github') {
    input.value = new Input({ kind, daily: kind === 'github' })
    preview.value = undefined
    go('add')
  }
  function scan() {
    return run(async () => {
      preview.value = await skills.Preview(input.value, '', false)
    })
  }
  function pick() {
    return run(async () => {
      const path = await skills.ChooseDirectory()
      if (path) {
        input.value.location = path
        preview.value = await skills.Preview(input.value, '', false)
      }
    })
  }
  function selectPlugins() {
    if (preview.value) {
      choose(preview.value.source)
      go('select')
    }
  }
  function manage(src: Source) {
    sourceId.value = src.id
    choose(src)
    go('manage')
  }
  function update(src: Source, rollback = false) {
    sourceId.value = src.id
    restore.value = rollback
    return run(async () => {
      preview.value = await skills.Preview(new Input(), src.id, rollback)
      await refresh()
      if (!preview.value.changed) {
        showToast(t('skills.latest'))
        return
      }
      choose(preview.value.source)
      go('update')
    })
  }
  function apply() {
    if (!preview.value) return
    sourceId.value = preview.value.source.id
    return commit(() => skills.Apply(preview.value!.token, targets.value), 'sources')
  }
  function configure(src: Source, sk: Skill, platform?: Client) {
    const changes = platform ? { [sk.name]: { ...sk.clients, [platform]: !sk.clients[platform] } } : {}
    return commit(() =>
      skills.Configure(src.id, changes, platform ? {} : { [sk.name]: !sk.follow }, src.daily),
    )
  }
  function edit(src?: Source, sk?: Skill) {
    return run(async () => {
      let v = new Draft({ clients: new Clients({ claude: true, codex: true }) })
      if (src && sk) {
        const raw = await skills.File(src.id, sk.name, 'SKILL.md')
        v = new Draft({
          id: src.id,
          title: sk.title,
          name: sk.name,
          description: sk.description,
          body: raw.replace(/^---\n[\s\S]*?\n---\n/, ''),
          clients: { ...sk.clients },
          follow: sk.follow,
          template: sk.files.includes('template.md') ? await skills.File(src.id, sk.name, 'template.md') : '',
        })
      }
      draft.value = v
      go('editor')
    })
  }
  function openFile(src: Source, sk: Skill, path: string) {
    return run(async () => {
      content.value = await skills.File(src.id, sk.name, path)
      viewFile.value = path
    })
  }
  return reactive({
    message,
    screen,
    catalog,
    busy,
    error,
    input,
    preview,
    sourceId,
    current,
    restore,
    draft,
    rules,
    content,
    viewFile,
    selected,
    query,
    client,
    status,
    rows,
    matches,
    active,
    groups,
    targets,
    go,
    run,
    refresh,
    commit,
    add,
    scan,
    pick,
    selectPlugins,
    manage,
    update,
    apply,
    configure,
    edit,
    openFile,
  })
}
export type SkillsState = ReturnType<typeof useSkills>

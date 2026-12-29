<script setup lang="ts">
import { ref, computed, onUnmounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, Document, Draft, clients, label, type Plugin } from '../../services/plugins'
import { McpServer, ServerType, testMcpConnection } from '../../services/mcp'
import { formToRecord, recordToForm } from '../Mcp/useMcpServers'
import { openExternal } from '../../utils/openExternal'
import { getErrorMessage } from '../../utils/errors'

const props = defineProps<{ draft: Draft; parent?: Plugin; manual: boolean; busy: boolean }>()
const emit = defineEmits<{ cancel: []; submit: [draft: Draft, name: string] }>()
const { t } = useI18n()
const v = ref(
  new Draft({
    ...props.draft,
    assets: { ...props.draft.assets },
    executable: [...(props.draft.executable || [])],
  }),
)
const isMcp = !!v.value.server
const form = ref(recordToForm(v.value.server || new McpServer({ type: ServerType.ServerTypeHTTP })))
const args = ref(JSON.stringify(v.value.server?.args || []))
const doc = ref(new Document({ raw: v.value.source }))
const raw = ref(!!v.value.source)
const pluginName = ref('')
const naming = ref(false)
const title = computed(() => v.value.title.trim() || (isMcp ? form.value.name : doc.value.name))
const reasons = ref<Partial<Record<string, string>>>({})
const preview = ref(false),
  testing = ref(false),
  message = ref(''),
  error = ref(''),
  assetPath = ref(''),
  assetText = ref('')
const code = (key: string) => t('plugins.' + key)
const advanced = ref(false)
const backup = ref({ ...form.value })
const pending = ref('')
const grant = ref('')
let timer: ReturnType<typeof setTimeout>
let disposed = false
let submitted = false
const savedGrant = computed(
  () =>
    v.value.authorized &&
    form.value.url.trim() === props.draft.server?.url &&
    form.value.oauthClientId.trim() === (props.draft.server?.oauthClientId || '') &&
    form.value.oauthClientSecret.trim() === (props.draft.server?.oauthClientSecret || '') &&
    form.value.oauthClientName.trim() === (props.draft.server?.oauthClientName || ''),
)
function cancelGrant() {
  clearTimeout(timer)
  if (pending.value) void api.CancelAuthorization(pending.value)
  pending.value = ''
}
onUnmounted(() => {
  disposed = true
  cancelGrant()
  if (grant.value && !(props.manual && submitted)) void api.CancelAuthorization(grant.value)
})
async function authorize() {
  error.value = ''
  testing.value = true
  try {
    const auth = await api.Authorize(build())
    if (disposed || !advanced.value) {
      await api.CancelAuthorization(auth.ref)
      return
    }
    pending.value = auth.ref
    await openExternal(auth.url)
    const poll = async () => {
      if (pending.value !== auth.ref) return
      const state = await api.AuthorizationState(auth.ref).catch(() => 'failed')
      if (pending.value !== auth.ref) return
      if (state === 'pending') {
        timer = setTimeout(poll, 1000)
        return
      }
      pending.value = ''
      if (state === 'authorized') {
        if (grant.value && grant.value !== v.value.authRef) void api.CancelAuthorization(grant.value)
        grant.value = auth.ref
      } else error.value = code('authFailed')
    }
    await poll()
  } catch {
    cancelGrant()
    error.value = code('authFailed')
  } finally {
    testing.value = false
  }
}
function openOptions() {
  backup.value = { ...form.value }
  grant.value = v.value.authRef
  advanced.value = true
}
function options(save: boolean) {
  cancelGrant()
  if (save) {
    if (v.value.authRef && v.value.authRef !== grant.value) void api.CancelAuthorization(v.value.authRef)
    v.value.authRef = form.value.oauth ? grant.value : ''
  } else {
    if (grant.value && grant.value !== v.value.authRef) void api.CancelAuthorization(grant.value)
    form.value = { ...backup.value }
    grant.value = v.value.authRef
  }
  error.value = ''
  advanced.value = false
}
watch(
  form,
  () => {
    message.value = ''
  },
  { deep: true },
)
function build() {
  const lines = form.value.type === 'http' ? form.value.headersText : form.value.envText
  const seen = new Set<string>()
  for (const line of lines.split('\n').filter((l) => l.trim())) {
    const key = line.split('=')[0].trim()
    const k = form.value.type === 'http' ? key.toLowerCase() : key
    if (!key || !line.includes('=') || seen.has(k)) throw Error('invalid_server')
    seen.add(k)
  }
  const srv = formToRecord(form.value, 0)
  if (srv.type === ServerType.ServerTypeStdio) {
    const list = JSON.parse(args.value)
    if (!Array.isArray(list) || list.some((k) => typeof k !== 'string')) throw new Error('invalid_server')
    srv.args = list
  }
  // 草稿测试不能把已保存的 OAuth 凭据发送给更改后的地址。
  srv.id = 0
  return srv
}
async function test() {
  testing.value = true
  error.value = ''
  message.value = ''
  try {
    const result = await testMcpConnection(build())
    message.value = code(result.success ? 'testOK' : result.needsAuth ? 'needs_auth' : 'testFail')
  } catch {
    error.value = code('testFail')
  } finally {
    testing.value = false
  }
}
async function convert() {
  doc.value = await api.Convert(doc.value, raw.value)
  v.value.source = doc.value.raw
}
async function action(mode: 'save' | 'convert' | 'preview') {
  error.value = ''
  try {
    if (advanced.value) {
      options(true)
      return
    }
    if (isMcp) {
      v.value.server = build()
      if (form.value.type === 'stdio' || !form.value.oauth) v.value.authRef = ''
    } else await convert()
    if (mode === 'convert') {
      raw.value = !raw.value
      return
    }
    if (mode === 'preview') {
      reasons.value = (await api.CheckDraft(props.parent?.id || '', v.value)) || {}
      preview.value = true
      return
    }
    submitted = true
    emit('submit', v.value, pluginName.value.trim() || title.value)
  } catch (e) {
    const reason = getErrorMessage(e, '')
    if (reason.startsWith('invalid_skill · ')) {
      error.value = code('invalid_skill') + reason.slice(13)
      return
    }
    error.value = code(
      getErrorMessage(e, 'invalid_skill') === 'edit_source'
        ? 'edit_source'
        : isMcp
          ? 'invalid_server'
          : 'invalid_skill',
    )
  }
}
if (raw.value) void action('convert')
function editText(path: string) {
  try {
    const data = atob(v.value.assets[path] || '')
    assetText.value = new TextDecoder('utf-8', { fatal: true }).decode(
      Uint8Array.from(data, (c) => c.charCodeAt(0)),
    )
    assetPath.value = path
  } catch {
    error.value = code('invalid_asset')
  }
}
function addText() {
  const text = new TextEncoder().encode(assetText.value)
  v.value.assets[assetPath.value] = btoa(Array.from(text, (b) => String.fromCharCode(b)).join(''))
  assetPath.value = ''
  assetText.value = ''
}
async function files(event: Event) {
  const chosen = Array.from((event.target as HTMLInputElement).files || [])
  for (const file of chosen) {
    if (file.size > 32 * 1024 * 1024) {
      error.value = code('invalid_asset')
      return
    }
    const reader = new FileReader()
    const path = (chosen.length === 1 && assetPath.value) || file.webkitRelativePath || file.name
    reader.onload = () => {
      v.value.assets[path] = String(reader.result).split(',')[1]
    }
    reader.readAsDataURL(file)
  }
  assetPath.value = ''
}
function move(path: string, event: Event) {
  const target = (event.target as HTMLInputElement).value.trim()
  if (!target || target === path || target in v.value.assets) return
  v.value.assets[target] = v.value.assets[path]
  delete v.value.assets[path]
  v.value.executable = v.value.executable.map((k) => (k === path ? target : k))
}
</script>
<template>
  <form class="pg-stack" @submit.prevent="action('save')">
    <h1 class="cs-page-title">{{ code(v.resourceId ? 'edit' : isMcp ? 'newMcp' : 'newSkill') }}</h1>
    <p class="pg-muted">{{ parent ? code('append') : manual ? code('previewHint') : code('autoCreate') }}</p>
    <div class="pg-columns pg-edit">
      <section class="cs-card pg-box pg-stack" :inert="preview">
        <h2 class="cs-section-title">{{ code(isMcp ? 'mcp' : 'skillContent') }}</h2>
        <div v-if="isMcp" class="pg-between">
          <div class="pg-filter">
            <button
              v-for="type in [ServerType.ServerTypeHTTP, ServerType.ServerTypeStdio]"
              :key="type"
              type="button"
              :aria-pressed="form.type === type"
              :disabled="advanced"
              @click="form.type = type"
            >
              {{ type === 'http' ? 'HTTP' : 'stdio' }}
            </button>
          </div>
          <button v-if="!advanced" type="button" class="pg-link" @click="openOptions">
            {{ code('advanced') }} ›
          </button>
        </div>
        <template v-if="advanced">
          <label
            >{{ code('timeout')
            }}<input v-model="form.timeoutText" type="number" min="1" max="300" class="cs-input"
          /></label>
          <template v-if="form.type === 'http'">
            <label><input type="checkbox" v-model="form.oauth" :disabled="!!pending" /> OAuth</label>
            <fieldset v-if="form.oauth" class="pg-stack" :disabled="!!pending || testing">
              <label>{{ code('oauthName') }}<input class="cs-input" v-model="form.oauthClientName" /></label>
              <label>Client ID<input class="cs-input" v-model="form.oauthClientId" /></label>
              <label
                >Client secret<input
                  class="cs-input"
                  type="password"
                  autocomplete="off"
                  v-model="form.oauthClientSecret"
              /></label>
              <button type="button" class="cs-btn" @click="authorize">{{ code('authorize') }}</button>
              <p>{{ code(pending ? 'authorizing' : grant || savedGrant ? 'authorized' : 'needs_auth') }}</p>
            </fieldset>
          </template>
          <p v-if="error" class="pg-danger">{{ error }}</p>
          <div class="pg-actions">
            <button type="button" class="cs-btn" @click="options(false)">{{ code('cancel') }}</button
            ><button type="submit" :disabled="!!pending || testing" class="cs-btn cs-btn--primary">
              {{ code('save') }}
            </button>
          </div>
        </template>
        <template v-else>
          <div class="pg-pair">
            <label
              >{{ code(isMcp ? 'mcpName' : 'skillName')
              }}<input v-model="v.title" class="cs-input" :placeholder="isMcp ? form.name : doc.name"
            /></label>
            <label v-if="isMcp"
              >{{ code('identifier')
              }}<input v-model="form.name" class="cs-input" required :disabled="!!v.resourceId"
            /></label>
            <label v-else-if="!raw"
              >{{ code('identifier')
              }}<input
                v-model="doc.name"
                class="cs-input"
                required
                :disabled="
                  !!parent?.resources.find(
                    (r) => r.id === v.resourceId && (r.written?.claude || r.written?.codex),
                  )
                "
            /></label>
          </div>
          <template v-if="isMcp">
            <template v-if="form.type === 'http'">
              <label
                >URL<input
                  v-model="form.url"
                  required
                  type="url"
                  class="cs-input"
                  placeholder="https://example.com/mcp"
              /></label>
              <label
                >{{ code('headers')
                }}<textarea v-model="form.headersText" class="cs-textarea" rows="4" placeholder="KEY=VALUE" />
              </label>
            </template>
            <template v-else>
              <label>{{ code('command') }}<input v-model="form.command" class="cs-input" required /></label>
              <label>{{ code('args') }}<input v-model="args" class="cs-input" /></label>
              <label
                >{{ code('env')
                }}<textarea v-model="form.envText" class="cs-textarea" rows="4" placeholder="KEY=VALUE" />
              </label>
            </template>
            <small v-if="form.type === 'http' && form.oauth"
              >OAuth · {{ code(v.authRef || savedGrant ? 'authorized' : 'needs_auth') }}</small
            >
            <div class="pg-row">
              <button class="cs-btn" type="button" :disabled="testing" @click="test">
                {{ code('test') }}</button
              >{{ message }}
            </div>
          </template>
          <template v-else>
            <label v-if="raw"
              >SKILL.md<textarea v-model="doc.raw" class="cs-textarea pg-code" rows="14" required />
            </label>
            <template v-else>
              <label
                >{{ code('when')
                }}<textarea v-model="doc.description" rows="1" class="cs-textarea" required />
              </label>
              <label
                >{{ code('markdown') }}<textarea v-model="doc.body" class="cs-textarea" rows="4" required />
              </label>
            </template>
            <div class="pg-between pg-attachments">
              <button type="button" class="pg-link" @click="action('convert')">
                {{ code(raw ? 'backBody' : 'viewSource') }}
              </button>
              <details>
                <summary class="cs-btn">
                  ＋ {{ code('addFiles') }} {{ Object.keys(v.assets).length || '' }}
                </summary>
                <div class="pg-stack">
                  <div v-for="(_, path) in v.assets" :key="path" class="pg-row">
                    <input class="cs-input" :value="path" @change="move(path, $event)" /><button
                      type="button"
                      class="pg-link"
                      @click="editText(path)"
                    >
                      {{ code('edit') }}</button
                    ><button type="button" class="pg-danger" @click="delete v.assets[path]">
                      {{ code('delete') }}
                    </button>
                  </div>
                  <input v-model="assetPath" class="cs-input" placeholder="templates/template.md" />
                  <input type="file" multiple @change="files" />
                  <textarea v-model="assetText" class="cs-textarea" :placeholder="code('textAsset')" />
                  <button class="cs-btn" type="button" :disabled="!assetPath" @click="addText">
                    {{ code('addAsset') }}
                  </button>
                </div>
              </details>
            </div>
          </template>
          <p v-if="error" class="pg-danger" role="alert">{{ error }}</p>
          <div class="pg-actions">
            <button type="button" class="cs-btn" @click="emit('cancel')">{{ code('cancel') }}</button>
            <button v-if="!manual" type="button" class="cs-btn" @click="action('preview')">
              {{ code('preview') }}
            </button>
            <button class="cs-btn cs-btn--primary" :disabled="busy || testing">
              {{ code(manual ? 'add' : 'saveView') }}
            </button>
          </div>
        </template>
      </section>
      <aside class="cs-card pg-box pg-stack">
        <template v-if="!manual">
          <h2 class="cs-section-title">{{ code(isMcp ? 'sharedMcp' : 'sharedSkill') }}</h2>
          <p class="pg-muted">{{ code(isMcp ? 'mcpScope' : 'skillScope') }}</p>
          <label class="pg-check"
            ><input
              v-model="v.selected"
              :disabled="preview || (!!parent && !parent.enabled)"
              type="checkbox"
            />{{ code(isMcp ? 'saveMcp' : 'saveSkill') }}</label
          >
          <small v-if="parent && !parent.enabled">{{ code('pausedHint') }}</small>
        </template>
        <p v-if="!manual" class="pg-muted">{{ code(isMcp ? 'gatewayOnly' : 'bothPaths') }}</p>
        <template v-if="!manual">
          <div class="pg-destination pg-stack">
            <h2 class="cs-section-title">{{ code('saveTo') }}</h2>
            <div class="pg-row">
              <span class="pg-avatar" :class="{ purple: !isMcp }">{{
                (parent?.name || pluginName || title).slice(0, 1)
              }}</span>
              <input
                v-if="naming"
                class="cs-input"
                v-model="pluginName"
                :disabled="preview"
                :placeholder="title"
                :aria-label="code('name')"
              />
              <strong v-else>{{ parent?.name || pluginName || title || code('name') }}</strong>
              <span class="pg-badge">{{ code(parent?.kind || 'custom') }}</span>
            </div>
            <template v-if="!parent && !preview"
              ><p class="pg-muted">{{ code('renameHint') }}</p>
              <button v-if="!naming" type="button" class="pg-link" @click="naming = true">
                {{ code('renamePlugin') }}
              </button></template
            >
          </div>
        </template>
        <div v-else class="pg-hint">{{ code('protect') }}</div>
        <div v-if="preview" class="pg-stack">
          <button type="button" class="pg-link" @click="preview = false">← {{ code('backEdit') }}</button>
          <strong>{{ code('preview') }}</strong>
          <p v-for="c in clients" :key="c">
            {{ label[c] }} ·
            {{ isMcp ? 'Portico / ' + form.name : '~/.' + c + '/skills/' + doc.name }}
            <small v-if="reasons[c] || !v.selected">{{ code(reasons[c] || 'off') }}</small>
          </p>
          <small v-if="!isMcp">SKILL.md {{ Object.keys(v.assets).join(' · ') }}</small>
        </div>
      </aside>
    </div>
  </form>
</template>

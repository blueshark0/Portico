<script setup lang="ts">
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, Document, Draft, Clients, clients, label, type Plugin } from '../../services/plugins'
import { McpServer, ServerType, testMcpConnection } from '../../services/mcp'
import { formToRecord, recordToForm } from '../Mcp/useMcpServers'
import { getErrorMessage } from '../../utils/errors'

const props = defineProps<{ draft: Draft; parent?: Plugin; manual: boolean; busy: boolean }>()
const emit = defineEmits<{ cancel: []; submit: [draft: Draft, name: string] }>()
const { t } = useI18n()
const v = ref(
  new Draft({
    ...props.draft,
    assets: { ...props.draft.assets },
    executable: [...(props.draft.executable || [])],
    clients: new Clients(props.draft.clients),
  }),
)
const isMcp = !!v.value.server
const form = ref(recordToForm(v.value.server || new McpServer({ type: ServerType.ServerTypeHTTP })))
const args = ref(JSON.stringify(v.value.server?.args || []))
const doc = ref(new Document({ raw: v.value.source }))
const raw = ref(!!v.value.source)
const pluginName = ref('')
const title = computed(() => v.value.title.trim() || (isMcp ? form.value.name : doc.value.name))
const preview = ref(false),
  testing = ref(false),
  message = ref(''),
  error = ref(''),
  assetPath = ref(''),
  assetText = ref('')
const code = (key: string) => t('plugins.' + key)
function build() {
  const srv = formToRecord(form.value, 0)
  if (srv.type === ServerType.ServerTypeStdio) {
    const list = JSON.parse(args.value)
    if (!Array.isArray(list) || list.some((k) => typeof k !== 'string')) throw new Error('invalid_server')
    srv.args = list
  }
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
    if (isMcp) v.value.server = build()
    else await convert()
    if (mode === 'convert') {
      raw.value = !raw.value
      return
    }
    if (mode === 'preview') {
      preview.value = true
      return
    }
    emit('submit', v.value, pluginName.value.trim() || title.value)
  } catch (e) {
    error.value = code(
      getErrorMessage(e, 'invalid_skill') === 'edit_source'
        ? 'edit_source'
        : isMcp
          ? 'invalid_server'
          : 'invalid_skill',
    )
  }
}
function addText() {
  const text = new TextEncoder().encode(assetText.value)
  v.value.assets[assetPath.value] = btoa(Array.from(text, (b) => String.fromCharCode(b)).join(''))
  assetPath.value = ''
  assetText.value = ''
}
async function files(event: Event) {
  for (const file of Array.from((event.target as HTMLInputElement).files || [])) {
    if (file.size > 32 * 1024 * 1024) {
      error.value = code('invalid_asset')
      return
    }
    const reader = new FileReader()
    const path = assetPath.value || file.webkitRelativePath || file.name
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
    <div class="pg-columns">
      <section class="cs-card pg-box pg-stack">
        <h2 class="cs-section-title">{{ code(isMcp ? 'mcp' : 'skillContent') }}</h2>
        <div class="pg-pair">
          <label
            >{{ code('display')
            }}<input v-model="v.title" class="cs-input" :placeholder="isMcp ? form.name : doc.name"
          /></label>
          <label v-if="isMcp"
            >{{ code('identifier')
            }}<input v-model="form.name" class="cs-input" required :disabled="!!v.resourceId"
          /></label>
          <label v-else-if="!raw"
            >{{ code('identifier')
            }}<input v-model="doc.name" class="cs-input" required :disabled="!!v.resourceId"
          /></label>
        </div>
        <template v-if="isMcp">
          <label
            >{{ code('transport')
            }}<select v-model="form.type" class="cs-select">
              <option value="http">Streamable HTTP</option>
              <option value="stdio">stdio</option>
            </select></label
          >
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
          <label
            >{{ code('timeout')
            }}<input v-model="form.timeoutText" type="number" min="1" max="300" class="cs-input"
          /></label>
          <div class="pg-row">
            <button class="cs-btn" type="button" :disabled="testing" @click="test">{{ code('test') }}</button
            >{{ message }}
          </div>
        </template>
        <template v-else>
          <label v-if="raw"
            >SKILL.md<textarea v-model="doc.raw" class="cs-textarea pg-code" rows="14" required />
          </label>
          <template v-else>
            <label
              >{{ code('when') }}<textarea v-model="doc.description" rows="2" class="cs-textarea" required />
            </label>
            <label
              >{{ code('markdown') }}<textarea v-model="doc.body" class="cs-textarea" rows="7" required />
            </label>
          </template>
          <button type="button" class="pg-link" @click="action('convert')">
            {{ code(raw ? 'backBody' : 'viewSource') }}
          </button>
          <details>
            <summary>{{ code('assets') }} ({{ Object.keys(v.assets).length }})</summary>
            <div class="pg-stack">
              <div v-for="(_, path) in v.assets" :key="path" class="pg-row">
                <input class="cs-input" :value="path" @change="move(path, $event)" /><button
                  type="button"
                  class="pg-danger"
                  @click="delete v.assets[path]"
                >
                  {{ code('delete') }}
                </button>
              </div>
              <input v-model="assetPath" class="cs-input" placeholder="templates/template.md" />
              <input type="file" @change="files" />
              <textarea v-model="assetText" class="cs-textarea" :placeholder="code('textAsset')" />
              <button class="cs-btn" type="button" :disabled="!assetPath" @click="addText">
                {{ code('addAsset') }}
              </button>
            </div>
          </details>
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
      </section>
      <aside class="cs-card pg-box pg-stack">
        <template v-if="!manual">
          <h2 class="cs-section-title">{{ code('distribute') }}</h2>
          <p class="pg-muted">{{ code('localHint') }}</p>
          <label v-for="c in clients" :key="c" class="pg-check"
            ><input v-model="v.clients[c]" type="checkbox" /> {{ label[c] }}</label
          >
        </template>
        <label v-if="!parent && !manual"
          >{{ code('saveTo') }}<input v-model="pluginName" class="cs-input" :placeholder="title"
        /></label>
        <strong v-else-if="parent">{{ code('saveTo') }} · {{ parent.name }}</strong>
        <div class="pg-hint">{{ code('protect') }}</div>
        <div v-if="preview" class="pg-stack">
          <strong>{{ code('preview') }}</strong>
          <p v-for="c in clients" :key="c">
            {{ label[c] }} ·
            {{ !v.clients[c] ? code('off') : isMcp ? form.name : '~/.' + c + '/skills/' + doc.name }}
          </p>
          <small v-if="!isMcp">SKILL.md {{ Object.keys(v.assets).join(' · ') }}</small>
        </div>
      </aside>
    </div>
  </form>
</template>

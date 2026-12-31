# Portico 插件管理改版与验收记录

## 本地存储与恢复（Schema 5）

插件索引保存在 `~/.portico/plugins.json`。每个技能有一个可编辑目录 `~/.portico/plugins/<插件 ID>/skills/<技能名>/`。技能名取自 SKILL.md 的 `name`。插件改名不改变路径，技能的资源 ID 仍用于跟踪选择和回执。不同插件的同名技能各自独立。启用时，Portico 在 `~/.claude/skills/<名称>` 和 `~/.codex/skills/<名称>` 创建指向同一目录的软链接。通过任一链接编辑文件，两端都会看到修改。停用时仅撤回与回执和目标都匹配的链接，保留技能内容。启停和查看列表无需读取全部附件。客户端不支持创建软链接或权限不足时，检查同步状态并在修复权限后重试。

同一插件内的技能可用 `../lark-shared/SKILL.md` 等相对路径引用相邻目录。引用不会自动启用其他技能。部分客户端先在客户端目录合并路径，停用被引用技能后可能无法读取。使用飞书消息时建议同时启用 `lark-im` 和 `lark-shared`。

### 扫描本地技能

在插件详情点击“扫描本地技能”可查看目录路径。把技能放到该目录的直接子目录中，目录名要与 SKILL.md 的 `name` 一致。点击“重新扫描”，检查结果后登记。只登记通过校验的技能，保持文件位置和内容不变，默认停用。来源插件中的新增项标记为个人技能，自建插件中的新增项标记为自建技能。已登记项不会被重新导入或重置基线。

新增、改名和更新时，Portico 会预先检查索引和目录占用。发现同名冲突会中止整次操作，请先解决冲突。登记时如果发现同名冲突，也需处理后重新扫描。个人技能需先撤回两端链接才能改名，改名后请检查引用旧名称的其他技能。

### 卸载插件

卸载前先删除个人技能，并将未登记的项目移出技能目录或完成登记和处理。无法安全读取技能时，检查文件并重试。发现来源技能有本地修改时，弹窗列出名称。取消会保留现有文件和启用状态。选择“放弃修改并卸载”将删除这些技能的正文、附件和脚本，不会创建本地插件。确认时会重新检查文件，内容发生变化时请重新打开卸载弹窗。

### 从插件市场导入

在“导入插件”中填写 GitHub 仓库或选择本地仓库根目录，点击“预览分发”。如果该目录本身没有单插件清单、技能或 MCP 配置，Portico 会读取 `.claude-plugin/marketplace.json` 和 `.agents/plugins/marketplace.json`，合并两份清单中指向同一目录的插件。市场条目须指向仓库内的本地目录，不支持引用其他仓库。也可以用“子目录”直接指定单个插件。

选择一个插件进行预览，确认导入后会回到列表，可以继续导入其他插件。每个插件单独保存来源和子目录，后续检查更新时直接读取该子目录。

### 批量切换插件

在插件列表或详情页切换总开关，选完后点“应用更改”。来源筛选不会清空选择，切回原值会抵消该项，“取消”放弃整批更改。应用前总开关只改变界面显示。插件停用时保留内部选择，单独切换技能或 MCP 仍即时生效。

每批先停用，再启用，最后统一发布共享 MCP 并刷新列表。同名资源可以在两个插件之间交接。如果最终仍有重名，优先保留正在使用的资源。多个新启用的插件按插件库顺序处理。若原链接被外部替换，保留现场并显示冲突，其他资源继续处理。

普通批次在 `~/.portico/plugin-state.json` 原子保存两次，分别记录操作意图和实际回执。旧版 SQLite 服务及旧客户端 MCP 绑定仍保留各自的写入确认。重启时按本批记录核对链接，未完成项可以单独重试。编辑插件等操作会将最新状态合入 `plugins.json`，再清理旧状态文件。请勿单独删除或还原状态文件。

### 更新技能

`Baseline` 记录上次成功应用的来源内容摘要，`BundleDigest` 记录 Portico 最近一次保存的内容摘要。确认更新前，Portico 复查来源、索引、客户端链接及本次涉及的本地技能。内容冲突以整个技能为单位，保留旧基线，其他变更照常应用。同名占用会阻断整个更新。

| 本地状态 | 来源变化 | 确认更新后的处理 |
| --- | --- | --- |
| 未修改 | 内容更新或删除 | 整体更新或删除，删除时撤回受管链接 |
| 已修改 | 无变化 | 保留 |
| 已修改 | 内容更新或删除 | 提示冲突，保留整个本地技能 |
| 个人添加 | 来源新增同名技能 | 中止更新，保留个人版本 |
| 个人添加 | 其他变化 | 保留 |
| 不存在 | 来源新增 | 导入，默认停用 |

### 迁移与回退

启动时自动迁移 Schema 2、3、4。Schema 1 在首次实际写入时迁移，保留原有分端选择。迁移先将旧索引原样备份到 `~/.portico/backups/plugins-v<版本>-<原文件摘要>.json`，再创建共享目录，仅替换与回执及库中内容均相符的客户端目录。已有修改或归属不明的客户端目录原样保留，请先备份并核对差异，再移动冲突目录并重试。Schema 4 迁移先核对并合入有效的启停状态，另存 `backups/plugin-state-v4-<原文件摘要>.json`（如有）。从原有 `plugins/skills/<资源 ID>/` 读取实际文件，包括直接编辑的内容，保留旧目录供回退，仅重定向仍由 Portico 管理的链接。旧版 `skills/library.json` 和 Schema 3 的 `plugins/bundles/` 保留供恢复使用。索引和备份可能含有凭据，请妥善保管。

升级前请在应用退出时备份 `~/.portico/` 和两个客户端的技能目录。回退前先另存升级后编辑的共享内容，再退出应用并恢复升级前同一时间点的索引、技能目录和客户端文件。仅恢复旧索引会导致回执与软链接不匹配。日常备份应同时保存 `plugins.json`、`plugin-state.json`（如有）、`plugins/<插件 ID>/skills/` 和客户端链接。

## 历史验收

本轮交付见 [2026-12-29 统一网关、共享开关与 V01–V21 验收记录](verification/2026-12-29/README.md)。保留 [12 月 28 日版](verification/README.md) 和下文 12 月 24 日的历史基线。旧版分端示例和绑定配置仅供追溯。

2026-12-24 · [Notion 清单](https://app.notion.com/p/440b924aaaab811e81b6c14272a212f9) · [Figma 关键状态](https://www.figma.com/design/tTvxpX6kIPGe0FoJBUhp1m/Portico?node-id=569-11811)

## T01 开发基线

开发前 `main` 位于 `c9f6c0b1ec2299950188f4b13af386b262daf004`，与本地记录的 `origin/main` 一致。`git status --porcelain=v1 --untracked-files=all` 没有输出，`git diff --quiet` 和 `git diff --cached --quiet` 均成功。已读 `CLAUDE.md`、构建任务、前端脚本及依赖声明。

- 原 MCP 流程从 `components/Mcp/useMcpServers.ts` 经 `services/mcp.ts`、`McpGatewayFacade.Save` 到 `mcpgateway/application.Service`。独立连接存储在 SQLite 的 `mcp_servers`，聚合器通过 relay 的 `/mcp` 暴露工具。原有接入只区分是否注入整个网关。
- 原技能流程从 `components/Skills/useSkills.ts` 经 `SkillsFacade`、`skills/application.Service` 到 `skills/infrastructure.Store.Commit`，库在 `~/.portico/skills/library.json`。已有文件摘要、临时目录和回退机制，缺少跨类型插件归属及按端独立的总开关。
- 首次运行前端测试缺少忽略的 Wails 绑定。按构建任务生成后，基线为 24 个文件、143 项测试通过，生产构建通过。受限环境无法开启 httptest 监听，在允许本地回环的隔离 HOME 重跑后，原有 22 个有测试的 Go 包通过。

## 改动与验收对应关系

| 任务 | 实现位置 | 运行证据 |
| --- | --- | --- |
| T02 | `internal/plugins/model.go`、`internal/skills/infrastructure/store.go`、`internal/app/bootstrap/container.go` | `TestMigrationAndSelection` 用旧库和中断遗留临时文件重复启动。独立 MCP 沿用原库，旧技能库原件保留。 |
| T03 | `frontend/src/components/shell/AppShell.vue`、`router/index.ts`、`components/Plugins/Index.vue`、`services/plugins.ts`、`internal/interfaces/wails/plugins_facade.go` | 侧栏只显示插件管理，更多菜单进入资源清单、来源、全局指令、同步、诊断和独立连接。旧技能地址重定向到全部技能。 |
| T04–T06 · V01 | `internal/plugins/edit.go`、`ResourceEditor.vue`、`plugins.css`、中英文 locales | `TestCreationAndRename` 验证两种创建顺序、重名、空白名、重启及改名只变更插件名称。前端测试验证 Esc、提交、取消和归属。 |
| T10 · V02–V03 | `internal/plugins/delivery.go`、`internal/mcpgateway/application/{aggregator,bindings,reconcile,tool_registry}.go` | `TestMixedSelectionAndIgnoredLegacyFields`、`TestBindingIsolation` 验证混合分发、总开关、旧关联、相同自报名称的工具隔离、错误调用拒绝、单端撤销及另一端继续调用。 |
| T12–T13、T15 · V04–V05 | `internal/plugins/import.go`、`internal/skills/infrastructure/{plugin,git}.go`、[最小配置样例](../examples/plugin.yaml) | `TestDocumentedExample`、`TestGenericPluginAndBounds`、`TestPinnedPublications`、`TestImportConflictRetry` 覆盖配置、手填、目录、去重、越界、不同账号、同名跳过和去敏预览。 |
| T14 · V05、V09 | `internal/platformproxy/infrastructure/plugin_entry.go`、`internal/interfaces/wails/mcp_gateway_facade.go`、`internal/plugins/delivery.go` | `TestIndependentAndSourceProtection` 验证旧条目与无关字段保留。`TestPartialDeliveryAndRetry` 用不可访问目录模拟单端失败，修复后重启并重复重试。 |
| T16 · V06 | `internal/plugins/import.go`、`components/Plugins/Index.vue` | `TestUpdateAndUninstall` 对比本地改动、模板、个人技能及预览后的上游变化。`TestAddedAndRemovedResourcesOnRefresh` 验证新增默认关闭、消失项保留和重复导入。 |
| T19–T20 · V07–V08 | `internal/plugins/remove.go`、`frontend/tests/plugins.test.ts` | 验证来源资源单删被拒、取消不提交、删除最后一项、撤回修改保护、个人技能转移及 ID 保持。 |
| T17–T18 · V09–V10 | `internal/plugins/{service,cli}_test.go`、`internal/mcpgateway/application/bindings_test.go`、本文 | 见下方工程检查、真实客户端及复测范围。 |

## 交互与设计

以清单给出的 Figma 版本号 `2436519360606524505` 为目标。MCP 读取的是链接当前节点，未独立核实历史版本快照。对照了总览、详情、新建技能、导入预览和 18 状态总图，保留仓库现有主题及控件。实际配置需要显示失败原因、写入状态、自由填写的插件名和资源标识。

在 1360 × 1000 的 Chrome 预览中，用 `frontend/src/mocks/plugins.ts` 的内存数据走完三资源创建、改名、两张归属清单及导入预览。[总览截图](overview.png) · [改名后截图](renamed.png)。开发浏览器里的示例不会写入本地。未对全部画板做逐像素比对，也未用原生 WebKit 窗口逐页验收。

手动复测时使用隔离 HOME 和空闲的 18100 端口。打开原生应用的「插件管理」，选择「添加 → 新建技能」，填写「变更摘要」、标识 `change-summary`、用途和 Markdown，仅勾选 Claude Code。进入详情后添加名为「变更档案 MCP」的测试服务，再添加「发布说明」技能。将插件改名为「版本发布助手」，从「更多」分别查看 MCP 服务和全部技能。重启后，三项标识和归属应保持一致。测试真实分发时使用有权限的测试上游，样例中的 example.org 仅用于解析。

## 工程检查

以下为仓库根目录的复测命令。Go 1.26.10，Wails 3.1.0，项目安装的前端依赖。先生成绑定，再构建前端供 Go 嵌入。已有 `frontend/dist` 时可直接生成绑定。

```bash
work=$(mktemp -d)
mkdir -p "$work/home"
export GOPATH="$(go env GOPATH)"
export GOCACHE="$work/cache"
wails3 generate bindings -f '-tags gtk3' -clean=true -ts
(cd frontend && pnpm test && pnpm build)
go vet -tags gtk3 ./...
go build -tags gtk3 -o "$work/Portico" .
HOME="$work/home" go test -tags gtk3 -race -count=1 ./...
git diff --check
```

本次前端 25 个文件、147 项测试通过，vue-tsc、Vite 生产构建、Go vet、GTK3 本机二进制构建和 Git 空白检查通过。Go 竞态测试覆盖 23 个有测试的包。未打包安装或发布。

### 三个固定样本

样本下载到临时目录，各自解压到下表目录，去掉 GitHub 压缩包顶层目录，不运行仓库脚本。默认测试在缺少环境变量时跳过这组网络样本。

| 目录 | 固定提交 | 结果 |
| --- | --- | --- |
| figma | [e72fb1f](https://github.com/figma/mcp-server-guide/tree/e72fb1f3551281c6e044c1fc6fcdb7e70317ff1e) | 1 MCP、18 技能，保留所需请求头 |
| notion | [b843b28](https://github.com/makenotion/claude-code-notion-plugin/tree/b843b2850319cfa1ce03a7e1d4743448cd80e4e2) | 1 MCP、13 技能，读取嵌套发布目录 |
| lark | [7a60dec](https://github.com/larksuite/cli/tree/7a60decf4cc4e3de2430c6d44a29734cb7ad72bd) | 0 MCP、25 技能。两端仅写入 lark-doc，整包摘要匹配 |

```bash
PORTICO_SAMPLES="$work" HOME="$work/home" go test -race -count=1 -v ./internal/plugins -run TestPinnedPublications
```

仓库入口沿用 GitHub 地址及本地目录。仅在已核实的三个完整 HTTPS 仓库根标记官方，其余来源保守标记为第三方。样本回归使用固定归档，未在线逐个验证 Git 分支、标签和私有仓库授权。手填与单次配置导入存为自建插件，仓库及目录保留来源，供手动更新。

### 真实客户端

`TestLocalCLIs` 使用临时 HOME、实际安装的 Claude Code 2.1.144 和 Codex CLI 0.180.0。测试使用临时端口上的 Portico 聚合器、固定响应的本地 MCP 上游。Claude Code 的模型响应由本机测试替身给出，Codex 用 app-server 临时线程直接调用。没有付费模型请求，未测试第三方账号、OAuth 或云端工具业务结果。此机 Codex 的 PATH 包装脚本依赖 HOME，因此显式指定 CLI 的实际绝对路径。

```bash
PORTICO_TEST_CLI=1 PORTICO_CODEX_BIN="$HOME/.npm-global/bin/codex" HOME="$work/home" \
  go test -tags gtk3 -race -count=1 -v ./internal/plugins -run TestLocalCLIs
```

- Claude Code 报告测试服务已连接，发给本地模型的请求包含测试技能，工具调用抵达上游。
- Codex 列出了测试技能和工具，实际调用收到 `sample-ok`。
- 两端均观察到成功的已建立会话请求。关闭后，旧绑定请求为 HTTP 403，CLI 列表不再包含该项，测试技能目录已撤回。另用 Go SDK 验证旧会话的列举与调用均被拒绝。
- 文件已写入只代表等待客户端重载。MCP 已连接表示观察到已建立会话的成功请求。技能没有通用的运行回执，界面不会仅凭文件存在宣称技能已执行。

## 数据保护与恢复

- 在 `~/.portico/plugins.json` 以 0600 权限原子保存插件、来源、文件、选择和回执。此文件可能含请求头及环境变量，请勿提交或分享。旧技能库保留，迁移后停用旧库写入，取消后台检查。供应商、会话和独立 MCP 数据沿用原存储。
- Claude Code 使用 `~/.claude.json`、`~/.claude/skills/`，Codex 使用 `~/.codex/config.toml`、`~/.codex/skills/`。每个插件 MCP 条目绑定独立随机值。原有未绑定的 `portico` 入口只能看到独立连接。总开关关闭保留选择，逐项清空后需要重新选择。
- 出现冲突时核对目标和本地修改。可取消该端勾选，或先自行保留外部文件并消除同名冲突，再在客户端同步中重试。来源在预览后变化时重新检查并确认。卸载前确认个人技能的去向，修改过的文件继续留在本地。
- 测试前请在应用关闭时备份隔离目录。正常撤回用插件开关或卸载。需要恢复测试快照时先关闭应用及两端，再将同一时刻的库和客户端配置、技能目录一起恢复。仅恢复旧目录会造成回执与实际文件不匹配。未模拟突然断电、跨进程竞争或所有操作系统权限模型。

# 插件管理 · 统一网关与共享启停

2026-12-29 · [Notion 清单](https://app.notion.com/p/440b924aaaab811e81b6c14272a212f9) · [Figma](https://www.figma.com/design/tTvxpX6kIPGe0FoJBUhp1m/Portico?node-id=431-7244) · [脱敏输出](results.txt)

本轮基于 `main` 的 `56050ec`。每个插件有一个总开关，每项 MCP 或技能有一个共享开关。两端各自接入 `http://127.0.0.1:18100/mcp`，入口名为 `portico`。未接入的端保留原设置。关闭某个服务后，两端已有会话再调用都会被拒。只修改客户端接入文件时，已打开的进程可能继续使用旧连接，需要重启客户端。

**V14 按本轮追加决定调整。** 原型中的端内别名用于旧版分项写入。现在插件服务仅在网关发布，外部同名键保持原样。旧别名仅用于按回执核实和撤回。旧配置缺少可信回执时不自动接管。旧分端选择不一致时保留原范围，只有用户确认后才扩大共享。

## 验证环境与边界

| 证据 | 本轮实际覆盖 |
| --- | --- |
| 原型对照 | 按页面列出的 48 个关联节点读取当前 Figma 图层、文案和操作目标，核对三视图、详情、停用和关空、范围确认、导入、更新、编辑与重试。沿用仓库组件与主题。未对所有历史画板做逐像素差分。 |
| 自动化 | Go 1.26.10，Wails 3.1.0，Linux GTK3。全量竞态检查 23 个包、510 个顶层测试，0 跳过。绑定、vet、原生构建、vue-tsc 和 Vite 通过。pnpm 10.16.1，27 个文件、187 个前端测试通过。并行运行有与 183 项基线相同的本机 3000 端口拒连告警，冻结依赖副本串行复跑无该告警。 |
| 浏览器 | Chrome 1360 × 1000。演示数据用于[总览](overview.png)、[详情](detail.png)、[技能](skills.png)和诊断。另将浏览器插件请求接至临时进程内的真实 PluginsFacade，使用临时 HOME 核验创建、分发、失败、更新、卸载和全局指令。其余界面服务使用演示数据。 |
| 原生应用 | GTK3 工作树中间快照，独立 HOME、XDG、网络命名空间和 Xvfb。点按两个旧服务，SQLite 开关由 1/0 经 0/0 到 0/1。重启后插件库摘要不变。再[停用父插件](native-parent-b-off.png)并恢复，SQLite 生效值 1→0→1。外部 Codex 文件摘要始终不变。匿名访问 /mcp 返回 401。最终二进制另行构建通过。 |
| 真实客户端 | Claude Code 2.1.354 与 Codex 0.180.0 真实进程，临时 HOME，同一个临时回环网关，本地模拟模型和 MCP 上游。Codex 使用 app-server。两端均发现并调用 probe__echo 后读回 effective，技能文件落盘仍仅报告待验证。真实技能加载通过两端各自返回内容单独核实。 |
| 未实测 | 第三方生产 OAuth、私有仓库鉴权、云端业务工具、用户日常配置、其他操作系统和发布安装包。OAuth 用回环授权服务，分支移动用临时 Git 仓库和进程级 URL 映射。迁移中断回放写入边界的磁盘快照。 |

## 实施索引

| 编号 | 变更或复核位置 | 关键结果 |
| --- | --- | --- |
| T01 | CLAUDE.md、应用装配、插件与网关调用链 | 基线复现按端开关、关空停用以及旧服务被前端当作独立配置 |
| T02 | internal/plugins/{migration,model,existing}.go、internal/app/bootstrap/container.go | 旧技能库和 schema 1 迁移到 schema 2。SQLite 正 ID 引用原行与指纹，凭据留在原库 |
| T03 | frontend/src/components/{Plugins,General}、shell/AppShell.vue、router、locales、mocks | 三视图共用同一份归属，设置和工作台均可进入客户端配置 |
| T04–T06 | ResourceEditor.vue、Plugins/Index.vue、plugins.css、internal/plugins/edit.go、oauth_draft.go | 统一编辑、预览、创建、追加和改名。授权引用在旧服务写入前先核对身份 |
| T10 | internal/plugins/delivery.go、internal/interfaces/wails/*facade.go、internal/mcpgateway/application/{aggregator,bindings,reconcile,service,tool_registry}.go | 共享开关和按端回执分离，撤销旧工具及过期处理函数，刷新工具后重置调用证据 |
| T12–T13 | internal/plugins/{config,import}.go、internal/skills/infrastructure | 复用清单与发布路径，冻结预览，校验重复键、目标和来源 |
| T14–T15 | internal/platformproxy/infrastructure/plugin_entry.go、internal/plugins/{alias,delivery}.go、service_test.go | 网关模板与回执复核，保留外部条目，纯技能分发不依赖网关 |
| T16 | internal/plugins/{import,update}.go、Plugins/Index.vue | 手动差异预览，仅向客户端传播已接受的文件变更 |
| T19–T20 | internal/plugins/remove.go、Plugins/Index.vue | 保护个人项、用户修改与剩余选择，撤回失败可续做 |
| T17–T18 | internal/plugins/*_test.go、frontend/tests/{plugins,clientSettings}.test.ts、本文和 results.txt | 真实双端、SDK 会话、原生窗口、浏览器和工程回归分开取证 |

## V01–V21 验收

各行结论限于所列环境及操作。业务名称使用脱敏样本，旧端内别名与未授权的云端场景未计作通过。

| 场景 | 输入、操作与结果 | 测试或截图 |
| --- | --- | --- |
| V01 创建和扩展 | 两种创建顺序均保留一个插件。实填变更摘要、变更档案和发布说明，改名重启后选择为开、开、关。两端仅有第一项技能，插件 ID 不变。 | `TestCreationAndRename`、`TestRenameRejectedPreservesCatalog`、[renamed.png](renamed.png) |
| V02 三视图联动 | 从资源列表切单项再回详情。每行一个开关，停用置灰，重开按原选择恢复。单项开关与实际 CLI 见 V10。 | `TestMixedSelectionAndIgnoredLegacyFields`、`plugins.test.ts`、[paused.png](paused.png) |
| V03 旧依赖 | 旧记录含 requires。关闭两个服务，重新开启周报和 PR 核对，重启并两次关开总开关。两端技能文件相同，服务保持关闭。网关拒调另用等价测试服务验证。 | `TestMixedSelectionAndIgnoredLegacyFields`、`TestSharedGatewayOpenSessions`、[independent.png](independent.png) |
| V04 飞书单选 | 固定归档发现 25 个技能、0 MCP。只选 lark-doc，停用重开后两端目录摘要与原包一致，均无 lark-shared。未运行脚本或登录飞书。 | `TestPinnedPublications/lark`、[skills.png](skills.png) |
| V05 导入冲突 | 预置禁用的 Codex docs。配置、手工及仓库格式按资源名核验。取消预览无写入，未选服务保存在库内，技能双端分发。同地址不同账户不合并。 | `TestImportConflictRetry`、`TestUnifiedGatewayProtectsIndependentKeys`、`TestGenericPluginAndBounds`、[conflict.png](conflict.png) |
| V06 个人技能与更新 | 手动更新时保留个人项和已有开关，新增项关闭。跳过本地编辑，只更新受管模板，未把库中跳过的修改传给客户端。重启不主动拉取。 | `TestUpdateAndUninstall`、`TestUpdateSkipsLibraryEditsOnBothClients`、`TestAddedAndRemovedResourcesOnRefresh` |
| V07 删除服务 | 删掉已启用的服务，两个 SDK 会话均无法再列出或调用该工具。验证其他插件仍可用、剩余技能和总开关保留、末项提示及空插件移除。 | `TestDeleteKeepsPluginAndPersonalChoices`、`TestSharedGatewayOpenSessions`、`TestRemoveResumeAfterRestart` |
| V08 卸载保留 | 先取消无修改，再卸载含个人技能的来源插件。原始资源禁止单删，个人项迁至新建的（本地）插件，外部同名配置字节不变。 | `TestUpdateAndUninstall`、`TestUninstallMigrateAndReinstall`、[personal.png](personal.png) |
| V09 失败、重启和撤销 | 目录 0500 和 SQLite 写入接口故障分别复现撤回失败。重启仍报告旧副本或仍启用的服务，修复后可重试。撤销意图后旧重试无效。 | `TestWithdrawalAfterRestart`、`TestLegacyPauseFailureAndUndo`、`TestReadOnlyClientRetry` |
| V10 真实双端 | 两端同时在线调用同一工具各成功一次。关一技能保留另一项，关闭服务后新会话不再发现。两个旧会话各尝试一次均被网关拒绝，上游新增调用 0 次。重开再停插件，两端技能撤回。 | `TestLocalCLIs/simultaneous`、`TestLocalCLIs/open-session`、`TestLocalCLIs/paused`、`TestSharedGatewayOpenSessions` |
| V11 视图和归属 | 工作台进入 MCP，切技能与插件，查看归属和详情。筛选、空区隐藏、单开关、外部只读与源码往返已核对。旧服务按 SQLite ID 恢复。 | `plugins.test.ts`、`TestExistingReadOnlyInventory`、[native-mcp.png](native-mcp.png)、[overview.png](overview.png) |
| V12 设置与诊断 | 原生窗口走通设置和指令入口。浏览器返回预览未写文件，确认仅写 Codex 受管段。两类诊断、切换工具及上下游后返回用演示数据核对。OAuth 仅测本地回调。 | `TestSelectedSections`、`clientSettings.test.ts`、[rules.png](rules.png)、[tools.png](tools.png) |
| V13 暂停和关空 | 暂停时追加和编辑只保存本地，不重试此前失败的撤回。来源更新后恢复最新内容。关掉最后一项仍显示总开关开启，重启后可直接选项。 | `TestPausedEditsAndEmptySelection`、`TestMovingGitReferenceAndSwitches`、`TestWithdrawalAfterRestart`、[all-off.png](all-off.png) |
| V14 统一网关替代端内别名 | 按补充要求验证。独立 docs 与网关同名服务共存，切换不修改外部连接。两个受管服务同名时保护已发布者，恢复插件只跳过冲突项，解除冲突再重试。原端内新建别名流程已取代，不计通过。 | `TestUnifiedGatewayProtectsIndependentKeys`、`TestGatewayNameOnResume`、`TestMigrationBindingReceipt` |
| V15 单端失败 | 手动选中技能并让 Codex 目录只读。Claude 成功，Codex 可稍后处理。列表和详情重试提示已写入待验证，原成功文件未重写。外部目录受保护，关闭后重试不重建。 | `TestReadOnlyClientRetry`、`TestDisableCancelsPendingSkillRetry`、`plugins.test.ts`、[write-failed.png](write-failed.png)、[retried.png](retried.png) |
| V16 迁移与重装 | 停用、重名拦截、取消和确认均已测。迁出后插件 ID 改变，个人 ID、文件与开关保持。重新安装相互独立，撤回中断可恢复。 | `TestUninstallMigrateAndReinstall`、`TestRemoveResumeAfterRestart`、`TestDeleteKeepsPluginAndPersonalChoices` |
| V17 统一编辑 | 正文与源码、附文件、两端只读路径和草稿返回已核对。切换 HTTP 与 stdio 仅提交当前字段。回环授权覆盖取消、失败、成功和错误身份，未验证云账号。 | `TestSkillRoundTripPreview`、`TestDraftOAuth`、`TestSQLiteMigrationRejectsWrongOAuthDraft`、[preview-skill.png](preview-skill.png) |
| V18 过期预览 | 推进临时 Git main、改库中源文件、客户端副本或任一层开关，旧确认均被拒。初次导入目标漂移和重读失败也使预览失效。重读后仅提交安全差异。 | `TestMovingGitReferenceAndSwitches`、`TestStaleTargetsAndPartialFiles`、`TestImportRequiresCurrentPreview`、[stale.png](stale.png) |
| V19 旧版迁移 | 隔离 SQLite 旧服务开关由开关改为关开，重启一致。同名外部项只读。插件、服务及技能分歧逐层确认，暂缓不扩权。中断快照重复启动，损坏回执和外改受保护。 | `TestSQLiteOwnership`、`TestSQLiteMigrationInterruptedSwitch`、`TestConfirmOldScope`、`TestMigrationSkillReceiptOwnership`、[scope.png](scope.png)、[native-restart.png](native-restart.png) |
| V20 首次保存与追加 | 单服务、单技能和混合导入逐一枚举选择组合。全空关闭，选中任一项才开启，追加不改变旧选择和总开关。 | `TestInitialAndAppend`、`TestCreationAndRename` |
| V21 接入边界 | Codex 断开后 Claude 仍调用成功。关掉一个服务再接入时 Codex 仅看见另一服务。双端均断开后仍能发现或撤回所选技能，没有自动接入。 | `TestLocalCLIs/reconnect`、`TestSharedGatewayOpenSessions` |

## 复跑和恢复

从仓库根目录运行。使用普通用户以验证只读权限。将固定发布归档去掉顶层目录后分别放在临时目录的 figma、notion、lark 下，测试只读解析样本，不执行其脚本。三组结果为 [Figma](https://github.com/figma/mcp-server-guide/tree/e72fb1f3551281c6e044c1fc6fcdb7e70317ff1e) 1 MCP 和 18 技能、[Notion](https://github.com/makenotion/claude-code-notion-plugin/tree/b843b2850319cfa1ce03a7e1d4743448cd80e4e2) 1 和 13、[飞书](https://github.com/larksuite/cli/tree/7a60decf4cc4e3de2430c6d44a29734cb7ad72bd) 0 和 25。

```bash
work=$(mktemp -d)
mkdir -p "$work/home"
export GOPATH="$(go env GOPATH)"
export PORTICO_CODEX_BIN="$(command -v codex)"
export COREPACK_HOME="${COREPACK_HOME:-$HOME/.cache/node/corepack}"
export HOME="$work/home" GOCACHE="$work/cache"
unset CODEX_HOME CLAUDE_CONFIG_DIR
wails3 task common:generate:bindings BINDING_FLAGS='-tags gtk3'
(cd frontend && pnpm test && pnpm run build)
go vet -tags gtk3 ./...
go build -tags gtk3 -o "$work/Portico" .
# 将三组归档放到 $work 下。需要可执行的 claude 和 codex。
PORTICO_SAMPLES="$work" PORTICO_TEST_CLI=1 go test -tags gtk3 -race -count=1 -v ./...
git diff --check
```

冻结依赖验证在单独的前端副本中运行 `pnpm install --frozen-lockfile --offline`、`pnpm test --no-file-parallelism --reporter=verbose` 和 `pnpm build`。缺少归档或 CLI 时应检查 SKIP 记录。

手动复测请用隔离账户，确认 18100 端口空闲。设置 → 客户端配置 → 接入与同步，预览并确认两端网关，重启测试客户端。插件管理 → 添加 → 新建技能，勾选启用，在详情追加测试 MCP 和未启用的技能。分别改名、停用、关空、重启并复核。验证临时上游时使用受控地址。诊断可从 MCP 视图进入，指令变更单独预览。

升级前关闭应用和客户端，成套备份 `~/.portico/plugins.json`、`~/.portico/app.db`、旧技能库、`~/.claude.json`、`~/.codex/config.toml`、两端的 skills 目录及全局指令文件。备份可能含凭据，留在本地。日常撤回使用开关或卸载，冲突先保留修改，修复权限后再重试。回退版本时在进程退出后恢复同一时刻的全套快照，避免库内回执和磁盘文件不一致。

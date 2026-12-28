# 插件管理改版与验证记录

2026-12-28 · [Notion 任务清单](https://app.notion.com/p/440b924aaaab811e81b6c14272a212f9) · [Figma](https://www.figma.com/design/tTvxpX6kIPGe0FoJBUhp1m/Portico?node-id=431-7244)

基线为 `feat/plugin-management` 的 `121e913b69ab19f625bda5e1ee37f7e846099135`。验收在提交前的工作树中完成，保留原未跟踪的 `AGENTS.md`。按清单顺序完成 16 项。下列结论限于已列环境和断言，18 项均有核验记录。

Linux Mint 21.3 amd64，Go 1.26.10，Wails 3.1.0，Node 24.19.0，pnpm 9.15.9。23 个有测试的 Go 包全量竞态回归通过，另选 40 个具名测试逐项复跑，无失败或跳过。前端 26 个文件 157 项通过，冻结依赖副本复测通过。vue-tsc、Vite、go vet、GTK3 构建均通过。原生进程退出时会话总线打印断开提示，窗口、只读摘要和 HTTP 检查在退出前完成。

固定归档读取得到 Figma 1 MCP 和 18 个技能（含必要请求头校验），Notion 1 MCP 和 13 个技能（嵌套路径），飞书 25 个技能。另测通用发布目录。原型中的业务名称以等价脱敏数据覆盖。

[测试输出节选](results.txt) · [原生工作台进入 MCP](native-mcp.png) · [演示总览](overview.png) · [MCP](mcp.png) · [技能](skills.png) · [改名](renamed.png) · [停用](paused.png) · [冲突](conflict.png) · [更新](update.png) · [迁移](migrated.png) · [指令预览](settings.png) · [工具视图](tools.png)

## 任务交付

| 任务 | 主要变更和复核位置 | 验证 |
| --- | --- | --- |
| T01 | `AGENTS.md`、原 `PluginsFacade`、`plugins.json`、`PluginEntry`、`CommitFiles` 和聚合器 | 基线 147 个前端用例、7 个相关 Go 包 |
| T02 | `internal/plugins/model.go`、`revision_test.go`、`service_test.go` | TestV1ReadOnlyUpgrade、TestMigrationAndSelection。重复启动、残留临时文件、损坏主文件和旧关联 |
| T03 | `frontend/src/components/Plugins/Index.vue`、`ClientSettings.vue`、`General/Index.vue`、`Mcp/Diagnostics.vue`、路由、双语文案、mocks、`internal/plugins/{existing,diagnostics}.go` | V11、V12 |
| T04 | `ResourceEditor.vue`、`internal/plugins/edit.go`、`internal/mcpgateway/application/oauth*.go`、`internal/interfaces/wails/plugins_facade.go`、`internal/app/bootstrap/container.go` | V01、V17 |
| T05 | `ResourceEditor.vue`、`edit.go`、`internal/skills/infrastructure/{plugin,store}.go` | V11、V17 |
| T06 | 插件详情和编辑服务，`frontend/tests/plugins.test.ts` | V01 |
| T10 | `internal/plugins/delivery.go`、`internal/mcpgateway/application/{aggregator,bindings,tool_registry}.go` | V02、V03、V09、V10、V13、V15 |
| T12 | `internal/plugins/{config,import}.go` 和导入预览 | TestConfigPaths、TestDocumentedExample、V05 |
| T13 | `import.go`、`internal/skills/infrastructure/plugin.go` | TestRootsAndFileIdentity、TestGenericPluginAndBounds、TestPinnedPublications |
| T14 | `internal/plugins/alias.go`、`internal/platformproxy/infrastructure/plugin_entry.go` | V05、V14 |
| T15 | 固定样本及单选回归，`internal/plugins/service_test.go` | V04 |
| T16 | `internal/plugins/update.go`、导入差异与确认界面 | V06、V18 |
| T19 | `internal/plugins/remove.go`、`delivery.go` 和删除对话框 | V07、V09 |
| T20 | 卸载、个人资源迁移与重试，`revision_test.go` | V08、V16 |
| T17 | `internal/plugins/cli_test.go`、`bindings_test.go`、`oauth_test.go`、`frontend/tests/{plugins,clientSettings}.test.ts` | 全量回归、真实 CLI、原生窗口与浏览器分开记录 |
| T18 | `docs/plugin-management/verification/` 与原 Notion 清单 | 逐项证据、复现、恢复和限制 |

## 场景记录

| 场景 | 结论与证据 | 复核动作及结果 |
| --- | --- | --- |
| V01 创建与扩展 | 通过 · TestCreationAndRename、TestRenameRejectedPreservesCatalog、Chrome | 分别从技能与 MCP 起步追加。改名、取消、重名、重启后 ID、三项资源、归属和选择保留。Chrome 走了技能起步。 |
| V02 两端选择 | 通过 · TestMixedSelectionAndIgnoredLegacyFields、TestPausedEditsAndEmptySelection | 两端分别选 MCP 和技能，整体关开恢复原选择，逐项清空后要求重选。 |
| V03 旧关联 | 通过 · TestMixedSelectionAndIgnoredLegacyFields、TestV1ReadOnlyUpgrade | 使用旧关联样本重启。技能选择不重开已关闭的服务，另一端不变。 |
| V04 飞书单选 | 通过 · TestPinnedPublications/lark | 只选 lark-doc。重启后两端整目录摘要与源一致，无 lark-shared 或新增 MCP，无登录或样本脚本执行。 |
| V05 导入冲突 | 通过 · TestConfigPaths、TestImportConflictRetry、TestIndependentAndSourceProtection | 三种入口共用预览。取消、跳过同名项、同地址不同键均保护独立配置。Chrome 实走 YAML 文件导入。 |
| V06 个人技能与更新 | 通过 · TestStaleTargetsAndPartialFiles、TestAddedAndRemovedResourcesOnRefresh、TestUpdateAndUninstall | 本地改一个文件后手动更新同技能另一文件。保留个人资源、已改文件和选择，新项默认关，来源删除不清理本地。使用本地来源。 |
| V07 单删 | 通过 · TestRemoveResumeAfterRestart、TestCreationAndRename、组件测试 | 取消不变。确认删除 MCP 保留其他资源，删除末项提示移除插件，失败后可续做。 |
| V08 卸载 | 通过 · TestUpdateAndUninstall、Chrome | 取消后清单未变。确认后个人技能进入同名加「（本地）」的插件，原独立键保留，端内别名撤回。 |
| V09 异常 | 通过 · TestPartialDeliveryAndRetry、TestReadOnlyClientRetry | 改写目标、只读、单端失败，重试检查冲突。成功端未重复写，变更过的文件未覆盖。 |
| V10 真实接入 | 通过 · TestLocalCLIs、TestBindingIsolation | 两款真实 CLI 发现技能并成功调用回环工具。撤回后旧绑定列举返回 403，新会话不再发现。SDK 单独核对越权列举、调用和另一端隔离。 |
| V11 三视图 | 通过 · TestExistingReadOnlyInventory、组件、Chrome、原生 GTK3 | 工作台进入 MCP，独立项只有「本地已有」，文件摘要不变。筛选、返回详情、切换技能及编辑复用同一资源。 |
| V12 设置与诊断 | 本地通过 · TestSelectedSections、clientSettings.test.ts、Chrome | 预览返回再确认，只写 Codex 指令。接入和指令独立。服务、网关诊断及上下游工具切换可返回。诊断数据为演示数据，OAuth 见 V17。 |
| V13 停用编辑 | 通过 · TestPausedEditsAndEmptySelection、组件 | 停一端后追加和修改，停用端不写入。两端全关、重启、主动恢复及清空后重选保留意图。 |
| V14 端内别名 | 通过 · TestClientAliasLifecycle、TestImportConflictRetry、Chrome | 预置同名禁用项。别名仍重名时拒绝，合法别名只作用于本端，重启、启停、撤回不动原键。 |
| V15 部分成功 | 通过 · TestReadOnlyClientRetry、TestPartialDeliveryAndRetry | Codex 目录设为 0500。失败重启后仍可重试，外部修改先阻止，解冲突后重试，成功端 inode 不变。运行中调用另见 V10。 |
| V16 迁移重装 | 通过 · TestUninstallMigrateAndReinstall、TestRemoveResumeAfterRestart | 重名先改，迁移后重命名、追加并重装原来源。插件 ID 独立，个人资源 ID、文件与停用选择保留。无个人资源不留空插件。 |
| V17 统一编辑 | 本地通过 · TestSkillRoundTripPreview、TestDraftOAuth、OAuth 系列与组件 | 源码、附件、执行位、预览返回、HTTP 和 stdio 切换、连接测试、授权取消、失败和成功返回。隔离授权服务器，真实第三方账号未实测。 |
| V18 预览过期 | 本地通过 · TestStaleTargetsAndPartialFiles、Chrome | 来源、库文件、端副本或选择变化令旧确认失效。预览 v2 后改为 v3，重读后只落 v3。无变化不可提交。远程分支或标签在线漂移未实测。 |

### 验证边界与未实测项

- **设计对照**　依据 [Figma 工作台](https://www.figma.com/design/tTvxpX6kIPGe0FoJBUhp1m/Portico?node-id=431-7244) 及关联视图、交互连线核对创建、选端、停用、冲突、更新和迁移。接口提供当前节点，无法独立确认与历史版本 2437970866278877106 逐像素相同。未逐屏重放全部原型连线。
- **原生与浏览器**　Linux GTK3 原生窗口实测启动、工作台进入 MCP、已有项只读、配置摘要、SQLite 及匿名网关请求 401。Chrome 使用 Vite 和临时进程直连真实 PluginsFacade 及隔离磁盘，三视图首页与诊断数据使用演示服务。没有在每个原生窗口逐条重放 18 个场景。
- **真实客户端**　Claude Code 2.1.144、2.1.352 与 Codex 0.180.0 都运行了真实二进制。Claude 通过本地模型响应触发工具，Codex 使用 app-server 临时线程。MCP 上游是回环探针。成功调用、撤回旧绑定 403、新会话不再发现均有断言。未使用付费模型、第三方生产服务或个人凭据，未验证长期运行会话的热更新。
- **阻塞与未实测**　无可用于本轮的隔离第三方授权账号，V12、V17 的真实云端同意页与回调未实测。V18 以本地来源替代在线变动，未在远程仓库实际移动分支或标签。补验时使用获准的测试租户和可写临时仓库，授权后重启并实际调用，再在预览和确认之间推进测试分支，核对旧确认被拒绝。固定样本只读解析。
- **未通过记录**　初次受限环境禁止回环监听，一轮全量竞态进程被中断，早期组件测试存在调用记录串用，旧预览测试重复使用过期对象。调整环境与测试后逐项重跑。最终执行范围内没有遗留失败。

### 手动复现与恢复

1. 使用非 root 临时账号或全新 HOME，隔离 XDG、CODEX_HOME 与 Claude 配置。先检查 18100 空闲，已有实例时保留该实例，在独立环境运行测试版。原生启动后从工作台「管理 MCP 服务」进入，检查预置的关闭项没有开关。
2. 在「插件管理 → 添加」新建技能并附文件，预览返回再保存，追加 HTTP MCP 和第二项技能，回车改名，重启复查。切换两端总开关和单项，分别核对临时目录中的 `.claude.json`、`.codex/config.toml`、两端 skills 目录及 `.portico/plugins.json`。不要把绑定、令牌或完整文件放入报告。
3. 在临时 Codex 配置写入禁用的 docs 项。导入含同名服务和 meeting 技能的 YAML，先取消再换名为 teamDocs，确认原件不变。给插件追加个人技能。修改来源模板，检查更新后再改一次，确认失效后重读。取消再确认卸载，检查自建插件与原独立键。
4. 在「设置 → 客户端配置 → 全局指令」只选 Codex，预览返回后确认，核对仅受管段变化。MCP 页分别进入服务诊断与网关诊断，切换工具清单上游和下游后返回。需验证调用时重载对应 CLI，执行下方独立探针测试。
5. 只在临时副本制造只读和冲突。失败后恢复该目录写权限，先备份外部修改，再选择别名或解除冲突，重试失败项。回退时退出测试进程，撤回测试项，保留迁移的个人文件，按需恢复同一隔离环境的整套备份。丢弃临时环境即可结束，勿覆盖真实用户目录。

### 复跑命令

以下在仓库根目录的临时工作副本运行。先按仓库说明安装 GTK3、WebKit、Wails 3.1.0、pnpm 9 等依赖，确保可用回环端口。以普通用户运行，root 会绕过目录权限测试。前端锁文件验证在独立副本执行，复用本机 pnpm 缓存，本轮没有替换工作区现有依赖。

```bash
set -e
w=$(mktemp -d)
export GOPATH="$(go env GOPATH)"
export GOCACHE="$w/cache" HOME="$w/home"
mkdir -p "$HOME" frontend/dist
unset CLAUDE_CONFIG_DIR CODEX_HOME
wails3 generate bindings -f '-tags gtk3' -clean=true -ts
(cd frontend && pnpm install --frozen-lockfile && pnpm test && pnpm build)
go vet -tags gtk3 ./...
go build -tags gtk3 -o "$w/Portico" .
```

同一终端下载固定样本，只提取到临时目录，不执行样本中的脚本。已有归档时可直接指定包含 figma、notion、lark 三个子目录的父目录。

```bash
set -e
while read -r dir repo rev; do
  curl --max-time 75 --retry 1 -fsSL "https://codeload.github.com/$repo/tar.gz/$rev" -o "$w/$dir.tgz"
  mkdir -p "$w/$dir"
  tar -xzf "$w/$dir.tgz" -C "$w/$dir" --strip-components=1 --no-same-owner
  printf '%s ' "$dir"; du -sh "$w/$dir"
done <<'EOF'
figma figma/mcp-server-guide e72fb1f3551281c6e044c1fc6fcdb7e70317ff1e
notion makenotion/claude-code-notion-plugin b843b2850319cfa1ce03a7e1d4743448cd80e4e2
lark larksuite/cli 7a60decf4cc4e3de2430c6d44a29734cb7ad72bd
EOF
export PORTICO_SAMPLES="$w"
go test -tags gtk3 -race -count=1 ./...
go test -tags gtk3 -race -count=1 -v ./internal/plugins ./internal/mcpgateway/application \
  -run 'Test(BindingIsolation|DraftOAuth|OAuth.*|PinnedPublications|ReadOnlyClientRetry|V1ReadOnlyUpgrade|StaleTargetsAndPartialFiles|UninstallMigrateAndReinstall)$'
```

真实客户端单独执行，确保 PATH 中为目标 Claude Code 二进制，并设置 Codex 可执行文件的绝对路径。分别核对两个子测试均为 PASS。缺少客户端时测试会跳过，单看包状态不足以证明通过。

```bash
claude --version
codex --version
export PORTICO_CODEX_BIN="$(command -v codex)"
PORTICO_TEST_CLI=1 go test -tags gtk3 -race -count=1 -v ./internal/plugins -run '^TestLocalCLIs$'
```

临时 HOME 中启动原生客户端的示例。只在 18100 空闲时执行，必要时在独立 Xvfb 中运行。

```bash
desktop=$(mktemp -d) || exit 1
mkdir -p "$desktop/.codex"
printf '[mcp_servers.localexisting]\nenabled=false\nurl="http://127.0.0.1:1/mcp"\n' > "$desktop/.codex/config.toml"
env -i PATH="$PATH" HOME="$desktop" DISPLAY="$DISPLAY" XAUTHORITY="$XAUTHORITY" \
  LANG=zh_CN.UTF-8 GDK_BACKEND=x11 XDG_CONFIG_HOME="$desktop/.config" \
  XDG_CACHE_HOME="$desktop/.cache" XDG_DATA_HOME="$desktop/.local/share" \
  dbus-run-session -- "$w/Portico"
```

---
name: lingtong-template-install
version: 1.0.0
description: "声明式应用模板（lingtong-app-blueprint/1）安装、校验、漂移检测、样例数据清理与 AI 安装前/安装后安全适配流程。使用 lingtong-cli template 子命令（validate/plan/install/status/uninstall/purge-demo）配合 ltm-cli 解耦物料获取与租户执行。触发词：template install、应用模板安装、蓝图校验、blueprint.json、draft_only、sample::、preserveColumns、AI 适配。"
---

# 声明式应用模板安装与 AI 适配（`lingtong-app-blueprint/1`）

本 Skill 规范 AI Agent 通过 `lingtong-cli template` 安装与调整来自物料中心的应用模板（遵循 Phase 1 v1.1 规范基线）。

## 1. 凭据与职责解耦原则

- **物料获取层（`ltm-cli`）**：仅持只读目录凭据 `ltm_` 拉取并校验模板包，落盘至本地工作目录（如 `./work/template-src`），并在 `lingtong-skills.lock.json` 记录 `blueprintPath` 与 `blueprintSha256`。
- **租户执行层（`lingtong-cli`）**：仅持目标租户 `apk-` Profile 执行校验、计划、安装与状态核对。
- **严禁跨层传递 Token**，严禁将任何凭据写入 `params.json`、页面 HTML、台账文件或回复内容。

## 2. 标准安装闭环（`draft_only`）

```bash
# 1) 离线校验蓝图、参数、占位符、demo-data 限制与静态安全扫描（零网络请求）
lingtong-cli template validate --dir ./work/template-src --params ./params.json --envelope

# 2) 只读生成安装计划：检测重名冲突与租户剩余可建表配额
lingtong-cli template plan --dir ./work/template-src --instance default \
  --params ./params.json --out ./work/install-plan.json --envelope

# 3) 向用户展示变更确认卡（文件夹/表/视图/页面草稿/样例行数/剩余表配额），确认后执行安装
lingtong-cli template install --plan ./work/install-plan.json \
  --state-file ./work/installations/default.state.json --confirm --envelope

# 4) 检查本地台账与线上漂移
lingtong-cli template status --state-file ./work/installations/default.state.json \
  --verify-remote --envelope
```

### 配额与体验版口径

- `template plan` 与 `template install` 会在建表前校验租户剩余可建表配额（如快麦看板需 `requiredTableQuota: 5`，体验版在 `trialTableLimit: 10` 配额余量内仅允许站内同源读表渲染模板；外部网关/任务中心定时同步需标准版及以上）。
- 余额不足时必须中止并提示用户，不得删表腾位。

### 幂等、断点续装与禁止自动发布

- 本地台账 `lingtong-installation-state/1` 权限固定 `0600`，零 Token。
- DAG 固定顺序：`folders → tables (含 schema/get 回读) → views → pages 草稿 (含逐字节回读) → sort → demoData`。
- 重跑 `template install` 会跳过已 `VERIFIED` 资源（0 重复资源）；对处于 `CREATED` 的页面先回读 `GET /page/get` 与 `GET /page/draft/source`，若发生 `baseVersionNo` 版本冲突必须中止且禁止覆盖。
- **安装器绝不调用 `POST /page/publish`**。安装完成后仅告知用户 `pageId` 与 `draftVersionNo`，由人工在预览界面确认后发布。

## 3. AI 安装前 / 安装后适配流程

### 安装前调整（Plan-time Adaptation）

1. 读取模板 `content/blueprint.json`、`guide.md` 与 `schemas/*.json`，确认用户业务诉求（品牌标题、表名前缀、泳道阶段 `statusStages`、`devRepoGroups` 等）。
2. 仅在本地工作副本调整 `params.json` 或增量扩展列；列表型参数遵守 `valueFormat: "csv_list"`（逗号分隔字符串）。安装前 `.html.tmpl` 源码必须保留唯一注释锚点 `<!-- LINGTONG_APP_BINDINGS_INJECT -->`；执行 `template install` 时，安装器会将其替换为 `<script>\nwindow.__LT_APP_BINDINGS__ = ...;\n</script>`（若配置 `legacyBindingAlias`，同步追加 `<legacyBindingAlias> = window.__LT_APP_BINDINGS__;`），因此安装后的页面草稿不再包含该注释锚点。
3. 必须重新运行 `template validate` 与 `template plan` 并向用户展示 **Diff 确认卡**。

### 安装后调整（Post-install Adaptation）

1. 先读取本地 `*.state.json` 获取 `basicDataId`、`schemaId`、`version`、`keyToId` 与 `pageId`。
2. 必须先回读线上最新状态（`lingtong-cli table schema query`、`GET /page/draft/source` 获取当前 `version` 与 `baseVersionNo`）。
3. 向用户出具 **变更 Diff 确认卡**：
   - 新增列清单（仅允许追加新列或改展示标题）
   - 视图与筛选调整摘要
   - 页面变更摘要与乐观锁 `baseVersionNo`
4. 用户确认后再执行：
   - `table schema update`（严禁删列/改类型/改主键），完成后同步更新台账 `keyToId` / `idToKey` / `version`。
   - 更新页面绑定：通过 `GET /page/draft/source` 回读的已安装草稿不再包含 `<!-- LINGTONG_APP_BINDINGS_INJECT -->` 注释锚点，适配时**不再依赖或查找该注释锚点**，应直接更新草稿 `<script>` 块中的 `window.__LT_APP_BINDINGS__` 对象（保持与新表/视图/字段/参数一致，做 `<`、`>`、`&` 等脚本安全转义），并保留既有 `legacyBindingAlias` 兼容赋值（如 `<legacyBindingAlias> = window.__LT_APP_BINDINGS__;`）。若选择从本地含唯一锚点的 `.html.tmpl` 源码重新渲染，则按安装器规则用更新后的 `<script>` 绑定块替换该锚点后再保存。
   - 调用 `POST /page/draft/save`（带 `baseVersionNo`，冲突则中止重读合并），随后强制 `GET /page/draft/source` 逐字节回读校验。
   - 标记台账 `customized: true`，**绝不自动发布**；提醒用户人工预览发布。

## 4. 八条不可逾越红线（`aiAdaptation.forbid`）

AI 在任何场景下均禁止以下 8 类操作：

1. `table_delete` — 禁止删除已建业务表或托管表。
2. `column_delete` — 禁止删除任何已有列。
3. `column_change_type` — 禁止修改已有列的数据类型。
4. `primary_key_modify` — 禁止变更或移除主键列（`primaryKey: true`）。
5. `overwrite_preserve_columns` — 禁止用同步/空值覆写 `preserveColumns` 人工保留列（如 `manualNote`、`mgmtWatch`、`manualRiskOverride`、`milestoneOwner`、`qualityFeedback`、`mgmtComment`、`manualStatusOverride`）。
6. `auto_publish_page` — 禁止未经人工确认调用 `POST /page/publish`。
7. `inject_credentials` — 禁止向页面/蓝图/样例数据/台账写入 `apk-`/`ltm-`/`lti-`/`glpat-` 等凭据、内网域名或私有 IP。
8. `external_network_fetch` — 禁止外域 `fetch`/XHR/`WebSocket`/非白名单 `<script src>`、`/gw/` 直调、`document.cookie` 与 storage Token 读取。

## 5. 样例数据清理、卸载与发布回滚

- 合成样例数据主键必须带 `sample::` 前缀。一键清理样例数据（绝不误删非 `sample::` 真实业务记录）：
  ```bash
  lingtong-cli template purge-demo --state-file ./work/installations/default.state.json --confirm --envelope
  ```
- 受控卸载（默认保护数据表，仅清理页面/视图/空文件夹；如需同时清样例数据加 `--purge-demo`）：
  ```bash
  lingtong-cli template uninstall --state-file ./work/installations/default.state.json --purge-demo --confirm --envelope
  ```
- 若人工发布后的页面需回退，引导用户在宿主页面或明确授权后调用 `POST /page/publish/switch` 切换回历史已发布版本。

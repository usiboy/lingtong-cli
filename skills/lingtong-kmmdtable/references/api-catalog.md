# 接口索引与调用方式

## 已有共享能力

表格、视图、透视表、仪表盘及连接器、模型、下载接口统一维护在 CLI 的 `internal/openapi/spec/openapi.json`，本 Skill 不复制这些接口及数据结构。通过已安装 CLI 的 `schema` 查询接口摘要，通过专用命令或 `service --help` 查询可用参数；需要完整 DTO 时查看共享规范的对应 `paths` 和 `definitions`。

| 能力 | 使用指引 | 参数查询入口 |
| --- | --- | --- |
| 表格、字段、记录、视图、分组 | [表格 Skill](../../lingtong-table/SKILL.md) | `lingtong-cli table --help`；`schema module basicdata`；`schema module tableView` |
| 透视表 | [透视表 Skill](../../lingtong-pivot-table/SKILL.md) | `lingtong-cli table pivot --help` |
| 仪表盘 | [仪表盘技能](../../lingtong-dashboard/SKILL.md) | `lingtong-cli service dashboard --help`；`schema module dashboard` |
| 连接器、模型等业务取数 | 按需求使用对应业务 Skill | `lingtong-cli schema search '关键词'` |
| 没有专用命令的接口 | [共享基础 Skill](../../lingtong-shared/SKILL.md#长尾-api-与自动命令serviceschemaapi) | `lingtong-cli service <模块> <操作> --help` |

例如：

```bash
lingtong-cli schema path /basicdata/save
lingtong-cli schema path /dashboard/save
lingtong-cli service dashboard query --help
```

## 本模块补充接口

共享规范尚未收录的接口，其方法、参数和关键返回字段直接维护在对应章节：

- [资源与文件夹](resources.md)：绑定应用、资源列表、文件夹增删改、菜单移动排序、图标替换。
- [页面接口与回传](page-api.md)：页面增删改查、草稿源码、保存、HTML 加载、发布和历史。
- [角色与资源权限](permissions.md)：资源授权、角色及成员管理，包含完整 Web 路径与调用限制。

资源（`/app/resource/*`）、页面（`/page/*`）及表格媒体（`/basicdata/media/*`）均已收录进内嵌 OpenAPI 规范，可通过 `lingtong-cli service` 或 `lingtong-cli api` 调用；权限章节中的 UPMS 接口在 `ltu-` 用户级 CLI Token 下受网关黑名单拦截。草稿 HTML 由浏览器加载，接口已记录不代表已在目标环境实测。

## 选择调用方式

优先使用专用命令，其次使用已收录在共享规范中的 `service` 命令；需要更灵活调用时使用 `api`。

- `api GET` 用 `--params`；`POST`/`PUT`/`DELETE` 同时支持 `--params` 与 `--data`。
- `api --data` 已原生支持顶层 JSON 数组与对象（并保留大整数精度），不会退化为普通字符串。
- multipart 文件导入仍须使用专用导入命令（如 `lingtong-cli table import`），不要当作 JSON 提交。
- 不将 UPMS 管理路径用于越权写操作；授权和 `ltu-` 能力边界见 [权限章节](permissions.md)。

接口有差异时修正其所属章节或共享规范；同一接口不再另建一份参数字典。

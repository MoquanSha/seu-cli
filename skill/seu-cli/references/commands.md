# 命令与常用参数

参数、登录要求、操作影响的权威来源是 `seu-cli schema`：

```bash
seu-cli schema                 # 全部命令及其 authentication / effect
seu-cli schema spending        # 某条命令的完整参数
seu-cli schema notices fetch   # 子命令路径同样适用
```

`authentication` 取值：`none`、`browser_session`、`desktop_session_for_live`。
`effect` 取值：`read`、`preview`、`prepare_draft`、`open_form`、`start_browser_session`、`end_browser_session`、`write_local_state`。

## 路由全表

| 领域 | 命令 | 登录 | 说明 |
| --- | --- | --- | --- |
| 自检 | `doctor` | 无 | 依赖、工作台、校园会话 |
| 自检 | `session` | 无 | 只读检查会话，不新建、不接管 |
| 自检 | `schema [command ...]` | 无 | 参数与影响 |
| 自检 | `services [name]` / `list` | 无（`--live` 需桌面会话） | 已接入服务；`--live` 读实时工作台。静态目录只是服务登记，不等于工作台可见应用；`catalog_unavailable` 时按 `fallback` 降级到静态目录 |
| 自检 | `catalog [keyword]` | 无 | 服务盘点、验证范围、办理条件 |
| 登录 | `login` | 无 | 打开登录页由用户完成；`--auto` 用钥匙串 |
| 登录 | `logout` | 无 | 收掉登录空间；用户空间需 `--force` |
| 校园卡 | `balance [all\|network\|card]` | 浏览器会话 | 校园卡与网费余额 |
| 校园卡 | `spending` | 浏览器会话 | 逐笔流水，按天与商户汇总 |
| 校园网 | `network summary` / `bills` / `topups` | 浏览器会话 | 用量、月账单、充值 |
| 报修 | `repair history` / `detail CODE` | 浏览器会话 | 我的诉求列表与详情 |
| 报修 | `repair schema` | 无 | 表单字段 |
| 报修 | `repair draft` | 无 | 校验并打印草稿（预览） |
| 报修 | `repair prepare` | 浏览器会话 | 填在线表单，不提交 |
| 报修 | `repair open` | 浏览器会话 | 在 Ego Lite 打开表单 |
| 教务 | `academic timetable` / `exams` | 浏览器会话 | 研究生课表、考试 |
| 教务 | `academic certificate-types` | 浏览器会话 | 当前研究生账号在官方页面可选的证明类型 |
| 教务 | `academic degree-progress` / `blind-review` | 无 | 学位及毕业进度、校盲评阅书的官方入口和办理指引 |
| 公开 | `academic lectures` | 无 | 教务处和研究生院公开讲座公告，按发布日期筛选 |
| 教务 | `grades` | 浏览器会话 | 四张成绩表与汇总 |
| 图书 | `library loans` | 浏览器会话 | 当前在借 |
| 图书 | `library rooms` | 浏览器会话 | 研修间区域与占用时段 |
| 财务 | `finance bills` / `invoices` | 浏览器会话 | 缴费平台：欠费、已缴、票据 |
| 财务 | `finance reimbursements` / `projects` / `remuneration` | 浏览器会话 | 综合信息平台：报销、经费、酬金 |
| 教室 | `classrooms` | 浏览器会话 | 校区楼栋树、教室占用 |
| 体育 | `sports` | 浏览器会话 | 我的预约、场馆、时段 |
| 第二课堂 | `activities` | 浏览器会话 | 活动与学时 |
| 评教 | `evaluation` | 浏览器会话 | 待评教与历史（只读） |
| 门户 | `portal apps [keyword]` | 浏览器会话 | 应用中心入口 |
| 门户 | `portal tasks` | 浏览器会话 | 我的待办 / 我的申请 |
| 门户 | `portal application NAME` | 浏览器会话 | 指定事项的办理状态；`--source` 传列表里显示的来源 |
| 公开 | `campus calendar` / `shuttle` | 无 | 校历、接驳车入口 |
| 公开 | `notices sources` / `fetch` / `sync` / `list` / `digest` | 无 | 公开通知与讲座 |

## 常用参数（以 `schema` 为准）

**所有需要认证的命令**

- `--space <编号>`：指定已有任务空间。
- `--resume`：用户已在该空间完成登录，让命令接管它。`--resume` 必须配 `--space`。

**`spending`**

- `--days N`：默认 7，含当天，按上海时间自然日。
- `--from YYYY-MM-DD --to YYYY-MM-DD`：必须成对传入，含起止两天；与 `--days` 择一。

**`repair history` / `repair detail`**

- `--status`：待受理（默认）、办理中、待评价、已评价、已取消。
- `--page N`：默认第 1 页。
- `detail` 要沿用列表里的状态与页码。

**`notices`**

- `--category`：讲座、教务、研究生、学生、就业、图书、后勤、保卫、财务、国际、学院、学校、其他。
- `--source`：可重复或逗号分隔。
- `--keyword`、`--limit`、`--days N`、`--since YYYY-MM-DD`（与 `--days` 择一）。
- `fetch` / `sync` / `digest` 联网；`list` 与 `digest --stored` 只读本地状态。
- `--state-dir <目录>` 或 `SEU_CLI_STATE_DIR`：改状态文件位置（默认 `~/.seu-cli/notices.json`）。

**`classrooms`**

- 无 `--campus`：返回校区 → 楼栋树。
- `--campus <校区>`（`--date` 默认今天）、`--building`、`--seats`（后两者需先给 `--campus`）。

**`sports`**

- 默认我的预约；`--resources` 场馆列表；`--resource <名称或 id> --date <日期>` 场馆时段；`--limit` / `--offset` 分页。

**`library rooms`**

- `--campus <校区>`、`--area <区域>`、`--date <日期>`。

**`finance`**

- `--page`、`--page-size`、`--search`、`--from` / `--to`（成对）、`--due-detail`、`--history`。

**`evaluation` / `activities` / `grades` / `academic` / `portal` / `balance` / `network` / `library loans`**

无必填参数；具体可选参数查 `seu-cli schema <命令路径>`。

## 登录时限覆盖

`SEU_CLI_SIGNON_TIMEOUT` / `SEU_CLI_SIGNON_SETTLE` / `SEU_CLI_SIGNON_POLL`（毫秒，缺省 15000 / 3000 / 100）。只在慢网或慢机器上放宽，不要为了让某一步通过而调大缺省值。

## 导出

本 CLI 不提供文件导出。需要日历或表格时，用 `notices` / `grades` / `academic timetable` 返回的 JSON 自行生成，并说明是自行拼装的。

## 三校区导航与生活

| 用户问题 | 命令（省略 `seu-cli`） | 结果的使用方式 |
| --- | --- | --- |
| 老图在哪里、最近的食堂 | `campus map 老图 --campus 四牌楼` 或 `campus map --near 桃园 --category dining --limit 3` | 名称和别名匹配后按目录坐标导航 |
| 从教学楼到图书馆 | `campus map --near 纪忠楼 --to 李文正图书馆` | 直线距离和步行、骑行时间估计 |
| 哪里能充电 | `campus chargers --campus 九龙湖 --near 桃园 --limit 3` | 离线模式 `directory_only`。实时接口用 `--endpoint URL` 或 `SEU_CLI_CHARGER_API`，`--alert-min N` 在 `live` 模式检查空位 |
| 常用电话、AED、快递 | `campus guide [关键词] --section contacts|aed|express` | 读取本地指引 |
| SEU Wiki 条目、热点 | `campus guide [关键词] --section wiki`、`campus guide --section hot` 或 `campus guide 关键词 --live` | 匿名只读检索。测试可覆盖 `SEU_CLI_WIKI_BASE` |
| 住宿、电费、充值 | `campus dorm`、`recharge guide --amount 20` | 在官方手机入口核对账务和支付 |
| 本科教务 | `academic timetable|exams|grades --level undergrad`、`academic pe`、`academic suzhi-lectures`、`academic aid` | 课表 JSON 可交给 `academic timetable-ics` |
| 数智东南消息及日程 | `campus messages --course-only --limit 5`、`campus schedule` | 根据用户问题筛选 |
| 预约 | `classrooms find/book`、`sports book/cancel`、`library rooms book/cancel`、`activities book` | 先 `schema` 查参数，预览并取得确认后才用 `--confirm` |
| 跨平台认证及 Agent | `login --auto`、`mcp` | 支持系统凭据库和 Chrome/Edge CDP 后端，MCP 使用标准输入输出 |

| 今日简报 | `today [--offline] [--campus ...] [--near ...]` | 汇总今日课表、附近充电棚、通知与桌面消息 |
| 本地偏好 | `config init|get|set` | 管理 `~/.seu-cli/config.json`（不存凭据） |
| 凭据向导 | `auth setup [--check]` | 跨平台检测或配置本机自动登录凭据 |
| 输出格式 | 全局 `--format auto|human|json|compact` | 非 TTY 默认 JSON，终端默认对齐表格 |

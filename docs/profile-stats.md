# Profile Stats · 统计契约、SVG 与发布验证

## 正式更新工作流

`Update Profile Statistics` 仅在 `gofurry/gofurry` 默认分支发布。`.github/workflows/grs.yml` 每日于 03:17 UTC（北京时间 11:17）调度，也支持手动触发。工作流使用 `ubuntu-latest`、10 分钟超时、固定并发组 `profile-statistics` 和 `contents: write`。Go 版本取自 `go.mod`。Actions Checkout 与 Setup Go 使用已验证的官方发布 SHA。

工作流运行 `go test ./...` 和 `go vet ./...`，使用内置 `GITHUB_TOKEN` 将实时结果写入独立暂存目录。完整性、XML 和安全检查通过后，确认 Git 暂存区为空，再复制并暂存正式清单中的六张卡片。有差异时以 `github-actions[bot]` 提交 `chore: update profile statistics`，通过普通 Git push 更新默认分支。若远程分支在运行期间已前进，需检查变更并从当前默认分支发起一轮新任务。检查或推送失败时，远程保留上一套有效资源。

可在 Actions 中选择 `Update Profile Statistics` → `Run workflow`，分支选择 `main`。也可用以下命令触发。[工作流入口](https://github.com/gofurry/gofurry/actions/workflows/grs.yml)

```sh
gh workflow run grs.yml --repo gofurry/gofurry --ref main
```

接入前基线为 `3170941`。正式切换清理了 `stats-organization/github-readme-stats-action`、`yoshi389111/github-profile-3d-contrib`、Night Rainbow 复制步骤及旧的 `stats.svg`、`top-langs.svg` 和 `night-rainbow.svg`。只读验证工作流和诊断脚本也已清理。

## 工程结构

| 路径 | 职责 |
| --- | --- |
| `cmd/profile-stats/` | 参数解析、数据源选择、组合预览、真实数据完整性校验、Job Summary 和本地输出目录交换 |
| `internal/github/` | GitHub GraphQL 查询、可见性筛选、分页、超时和有限重试 |
| `internal/stats/` | 输入模型、UTC 日期窗口、每日校验和七日聚合 |
| `internal/render/` | `go:embed` 模板、主题、图表坐标、SVG 渲染 |
| `testdata/profile-synthetic.json` | 365 个完整 UTC 日期的合成数据，可脱网复验 |
| `.local/profile-preview/` | 已由 Git 忽略的本地预览输出 |

`go.mod` 的最低版本为 Go 1.27.0。本阶段使用 Windows 上的 Go 1.27.4 验证，运行时依赖 Go 标准库。[Go 版本记录](https://go.dev/doc/devel/release#go1.27.0)

## GitHub API 和统计口径

实时模式通过 `POST https://api.github.com/graphql` 按登录名查询一个 `User`。本人在 LibreCosta 等组织仓库的可见贡献可计入 Contributions 和 Activity。Overview 的仓库指标仅覆盖个人拥有的仓库。`--end` 只影响 Contributions 和 Activity。Overview 中 Stars、Forks、Followers 和 Public repos 为查询时的可见数据，PR 与 Issue 则为查询时的可见累计数。[GitHub GraphQL Users 字段](https://docs.github.com/en/graphql/reference/users)

公开仓库筛选同时使用 `ownerAffiliations: [OWNER]`、`visibility: PUBLIC` 和 `isFork: false`，并在客户端复核所有者和筛选条件。符合条件的公开归档仓库也参与统计。Stars、Forks 与 Public repos 共享一次 `pageInfo.endCursor` 分页，全部读取后分别求和或计数。缺失 Stars 或 Forks 字段时，仅对应总数不可用。若仓库节点或筛选字段缺失而无法确认归属，三个仓库指标均不可用。[GitHub GraphQL Repository 字段](https://docs.github.com/en/graphql/reference/repos#repository)

| 卡片 | 字段 | 口径 |
| --- | --- | --- |
| GitHub Overview · Stars earned | `User.repositories.nodes.stargazerCount` | 符合筛选条件的仓库收到的 Stars 之和。 |
| GitHub Overview · Forks received | `User.repositories.nodes.forkCount` | 符合筛选条件的仓库的 Fork 数之和。采用 GitHub 的仓库网络计数。 |
| GitHub Overview · Followers | `User.followers.totalCount` | GitHub 返回的当前关注者数量。 |
| GitHub Overview · Public repos | `User.repositories.nodes` | 符合筛选条件的不同仓库数量。 |
| GitHub Overview · Pull requests | `User.pullRequests.totalCount` | GitHub 对查询凭据可见的用户级累计 PR 数。 |
| GitHub Overview · Issues | `User.issues.totalCount` | GitHub 对查询凭据可见的用户级累计 Issue 数。 |
| Contributions · Commits | `contributionsCollection.totalCommitContributions` | 窗口内 GitHub 归到该用户的 commit contribution 数。 |
| Contributions · Pull requests | `contributionsCollection.totalPullRequestContributions` | 窗口内 GitHub 计入该用户的 PR 创建贡献数。 |
| Contributions · Code reviews | `contributionsCollection.totalPullRequestReviewContributions` | 窗口内 GitHub 归到该用户的 review contribution 数。 |
| Contributions · Repos committed | `contributionsCollection.totalRepositoriesWithContributedCommits` | 窗口内用户提交过代码的不同仓库数，直接采用官方去重计数。 |
| Contributions · Issues opened | `contributionsCollection.totalIssueContributions` | 窗口内 GitHub 计入该用户的 Issue 创建贡献数。 |
| Contributions · Repos created | `contributionsCollection.totalRepositoryContributions` | 窗口内 GitHub 计入该用户的仓库创建贡献数。 |
| Contribution Activity | `contributionCalendar.weeks.contributionDays.date`、`contributionCount`、`contributionCalendar.totalContributions` | 每日贡献日历是活动摘要与折线的来源，API 日历总计用于交叉核对。 |

### 数据可见性与权限

- 仅从 `GITHUB_TOKEN` 环境变量读取实时认证。运行时应提供只能读取公开 Profile 数据的现有凭据。对于私有活动，范围限于账号已选择公开、GitHub 向无仓库权限查看者展示的匿名聚合。类别计数仍以 API 在该凭据下实际返回的值为准。[Profile 贡献可见性](https://docs.github.com/en/account-and-profile/reference/profile-contributions-reference#who-can-see-your-contributions-and-achievements)
- 统计查询只取用户级计数、日历与公开仓库的筛选字段、Stars 和 Forks。请求字段中没有仓库名称、提交、Issue 或 PR 内容。程序也不会输出 Token 或 GitHub 原始错误消息。
- 统计前检查响应中的 OAuth scope，发现超出公开数据用途的经典 scope 即终止。fine-grained、GitHub App 与 Actions Token 的有效访问范围无法由此头部完整推断，运行方须验证凭据的实际数据可见性。Actions 的 `GITHUB_TOKEN` 是安装访问令牌，授权范围受工作流仓库和权限设置约束。[Actions GITHUB_TOKEN](https://docs.github.com/en/actions/concepts/security/github_token)
- 缺失的独立标量显示为长破折号，辅助文本读作 `Unavailable`，显式零值显示为 `0`。HTTP 请求每次最多 15 秒，读取有大小限制，临时请求失败最多尝试三次。限流遵从 GitHub 给出的重试时机，超过 3 秒等待预算时直接返回错误。API 获取阶段有 2 分钟总时限。GraphQL `errors`（包括混有 `data` 的响应）、无法完成的分页和结构校验失败会终止生成。[GraphQL 限流与查询限制](https://docs.github.com/en/graphql/overview/rate-limits-and-query-limits-for-the-graphql-api)

## UTC 窗口与活动计算

- 默认结束日是运行时 UTC 日期的前一天。以结束日为末日向前数 365 个完整日期，首末日期均计入。GraphQL `from` 为首日 UTC 零点，`to` 为末日 UTC 最后时刻。日期按日历处理，包括跨年和 2 月 29 日。[`contributionsCollection` 参数](https://docs.github.com/en/graphql/reference/users#user)
- Total contributions 为窗口内 `contributionCount` 之和。Active days 为窗口内计数大于零的日期数。Weekly average 为 `总数 ÷ 365 × 7`。摘要有一位小数，水平虚线按未舍入的结果定位。摘要周均不可用时，图中省略该参考线和对应图例。
- 从窗口末日向前对齐连续七天，每个完整桶绘制在其结束日期。365 天产生 52 个完整七日桶和一个最早的单日桶。单日桶以空心点单独标出，按实际贡献次数计入总量。
- Peak week 为 52 个完整七日桶中的最大值，并列时选结束日期最近的一周。首日桶排除在峰值计算之外。任一完整周数据缺失或 API 总计与日值矛盾时，峰值和其标记均不可用。仅首日缺失时，若 52 个完整周均有效且 API 总计未与已知小计矛盾，仍可报告峰值。
- 重复日期、非法日期、负数或溢出使生成失败。缺日期或 `null` 计数使总贡献、活跃日和周均不可用，对应桶成为断点，其他完整桶仍可绘制。显式的 `0` 作为已知数据参与摘要和画图。
- 所有窗口日期有效时，API 总计应等于窗口日值之和。如果响应还包含窗口外的明确日期，也接受 API 总计等于全部有效返回行之和，窗口外日期仍排除在统计和图表之外。API 总计缺失时保留日值派生摘要并标示未能核对。总计有无法解释的差异时隐藏活动摘要，保留完整桶并标示差异。

## SVG 与组合预览

| 项目 | 规范 |
| --- | --- |
| 组合 | Overview 在左、Contributions 在右，各 392 × 168 px，使用对齐的 3 × 2 指标网格。Contributions 日期在右上角。Activity 在下方，800 × 300 px，摘要使用四列。卡片间距 16 px，8 px 圆角，2 px 边框。 |
| 数字 | 使用系统字族和等宽数字特性，主要读数使用正文色。峰值可使用强调色，超长数字按列宽收紧。 |
| 图表 | 2 px 折线采用原绿色（Light）或琥珀至暖橙渐变（Dark）。面积使用低透明度垂直渐变。动态 Y 轴容纳数据和周均参考线，图例居中。标注最近的最高完整周，部分桶与缺失周保留既有绘制方式。 |
| 可访问性 | SVG 含 `viewBox`、`title`、`desc` 和图像角色，使用系统字族和线性图标。单独打开每张合成 SVG 时可见 `Sample data`。 |

| 主题令牌 | Light | Dark |
| --- | --- | --- |
| 背景 / 边框 | `#FFFFFF` / `#D0D7DE` | `#0D1117` / `#30363D` |
| 正文 / 辅助文字 | `#1F2328` / `#656D76` | `#E6EDF3` / `#8B949E` |
| 标题图标 / 指标图标 | `#1A7F37` / `#656D76` | `#FBBF24` / `#E5A54B` |
| 折线 | `#1A7F37` | `#FBBF24` → `#F59E0B` → `#FB923C` |
| 面积 / 峰值 | `#1A7F37` / `#1A7F37` | `#F59E0B` / `#FBBF24` |
| 周均参考线 / 网格 | `#8C959F` / `#D8DEE4` | `#8B949E` / `#30363D` |

本地 HTML 同页显示两套主题。视口宽度不超过 720 px 时，顶部卡片改为单列，保持指标标签可读。视口宽度小于 652 px 时，折线图支持横向滚动并维持最小显示宽度 620 px，便于查看日期、刻度和峰值。SVG 的原始尺寸固定。

## CLI

从仓库根目录运行。合成预览默认采用 fixture 中的 UTC 结束日，`--end` 如同时提供须与其一致。

```sh
go run ./cmd/profile-stats --fixture testdata/profile-synthetic.json
```

如果已通过认证环境提供受限的 `GITHUB_TOKEN`，可以运行实时模式。若直接使用默认路径，实时预览会更新该路径下的一整套输出。

```sh
go run ./cmd/profile-stats --username gofurry --output .local/profile-preview
```

`--username` 默认为 `gofurry`。`--output` 默认为 `.local/profile-preview`，应指向专用目录。`--end YYYY-MM-DD` 以指定的完整 UTC 日期为统计末日。`--require-complete` 要求实时数据、12 项账户和贡献指标、经总量核对的 365 个完整日，以及通过静态资源和合成标记检查的六张 SVG。`--summary` 把经过筛选的聚合结果写入 `GITHUB_STEP_SUMMARY`。fixture 格式为 `end` 加 `stats` 对象，字段示例见 `testdata/profile-synthetic.json`。

输出包含 `overview-light.svg`、`overview-dark.svg`、`contributions-light.svg`、`contributions-dark.svg`、`activity-light.svg`、`activity-dark.svg` 和 `index.html`。直接打开 `index.html` 即可查看。生成器在同一父目录中暂存全部文件，校验 SVG XML 和预览页的图片引用，再锁定目标并交换目录。目录含有其他文件时保留现状。若安装新目录失败，会尝试还原上一套文件，还原失败时保留备份并返回其路径。相同数据、窗口和主题产生相同 SVG 字节。

## README 与正式资源

`profile/` 仅发布以下文件，由 README 的 GitHub Stats 区块通过相对路径和 `<picture>` 选择主题，Light 为回退。前两张卡片按各自 392 px 自然宽度排版，Activity 为 800 px。GitHub 的图片最大宽度规则使上方两张卡片在空间不足时自动换行，保留各卡片自然比例。Activity 下方提供两套全尺寸 SVG 入口，便于在窄屏放大查看坐标轴和图例。[GitHub Profile](https://github.com/gofurry) · [GitHub 响应式图片说明](https://docs.github.com/en/get-started/writing-on-github/getting-started-with-writing-and-formatting-on-github/quickstart-for-writing-on-github#adding-an-image-to-suit-your-visitors)

| 卡片 | Light | Dark |
| --- | --- | --- |
| GitHub Overview | `overview-light.svg` | `overview-dark.svg` |
| Contributions | `contributions-light.svg` | `contributions-dark.svg` |
| Activity | `activity-light.svg` | `activity-dark.svg` |

## 验证和已知限制

- `gofmt`、`go test ./...`、`go vet ./...` 均通过。HTTP 模拟测试覆盖 GraphQL 解析、错误与限流，以及三个仓库指标的联合分页和筛选。统计和渲染测试覆盖日期边界、峰值并列、部分桶、缺失与重复日期、未舍入周均线、零值及大数值、SVG XML 和旧输出回滚。正式发布前消除了模板生成的行末空格，使 SVG 可以通过 `git diff --check`。`go list -m all` 只列出本模块。
- 合成数据覆盖 `2025-12-01` 至 `2026-11-30`。预期 Activity 为 `922` 次贡献、`241` 个活跃日、周均 `17.7`，峰值为 `2026-01-20` 至 `2026-01-26` 的 `56` 次贡献。
- 连续两次生成的六张 SVG 和 HTML 的 SHA-256 分别一致。使用 Edge 直接打开本地文件，检查了 920、690 和 390 px 视口的卡片对齐及窄屏滚动。常规合成数据与接近 `int64` 上限的压力数据都通过了 SVG 文字边界和重叠检查。SVG 文本与卡片底色的对比度最低为 Light 5.08:1、Dark 6.15:1。
- GitHub 的归因条件、计数限制和可见性适用于这些指标；账户迁移、仓库转移和 GitHub 异步刷新也可能改变后来查询到的结果。[GitHub 贡献计数规则](https://docs.github.com/en/account-and-profile/reference/profile-contributions-reference)
- 目录交换含两次重命名，读者可能在两次操作之间短暂看不到目标目录。若进程在交换期间被强制中止，可从同级 `.profile-stats-*` 目录中的 `previous` 恢复，确认生成进程已结束后再清理残留锁。

## Profile-B 真实数据验证

目标仓库的 `ubuntu-latest` 运行器使用 `contents: read` 的内置 `GITHUB_TOKEN` 成功取数和渲染。GraphQL 总计、逐日加总、完整日期和各卡片字段均通过核对。与匿名公开 Profile 日历之间 5 次净差的来源定位为本次窗口内对行内评论型 PR review 的计入差异。正式卡片采用经过验证的受限 GraphQL 口径。

### Actions 实测

| 检查 | 结果 |
| --- | --- |
| 凭据及环境 | `gofurry/gofurry` 仓库的 Actions 安装令牌，`contents: read`。Go 由 `go.mod` 设置，GitHub CLI 会话仅用于触发任务、获取状态及下载验证产物。 |
| 窗口 | `2025-11-30` 至 `2026-11-29` UTC，首尾均含。365 日完整，其中 148 日为显式零值，52 个完整七日桶和 1 个初始部分桶。 |
| Overview | Stars 187、Forks 8、Followers 15、Public repos 27、Pull requests 159、Issues 209。真实仓库查询完整返回，合格仓库数少于单页上限。跨页和异常游标由测试覆盖。 |
| Contributions | Commits 2334、Pull requests 159、Code reviews 1、Repos committed 46、Issues opened 209、Repos created 32。六项字段均返回数值。 |
| Activity | API 总计和每日加总均为 2736，活跃日 217，周均 52.5，峰值 165（`2026-11-09` 至 `2026-11-15`）。 |
| 匿名受限活动 | GraphQL `restrictedContributionsCount` 返回 0。该值限定于此令牌、此窗口和账号公开设置下的回传数据。 |
| 验证产物 | 六张真实 SVG 通过 XML、外部资源和合成标记检查，第一次和第二次运行的 SHA-256 逐文件一致。验证产物保留三天。 |

- 首次受限验证与六张 SVG。[验证运行](https://github.com/gofurry/gofurry/actions/runs/46493260744)
- 同窗口逐日对比及复测 SVG。[日历诊断运行](https://github.com/gofurry/gofurry/actions/runs/46493994815)
- 七个差异日的单日 GraphQL 日历与 PR review 计数复核。[逐日 review 诊断运行](https://github.com/gofurry/gofurry/actions/runs/46494563984)

### 差异定位

从匿名公开日历提取同一窗口的 365 个日期和日计数，仅用于交叉核对。公开日历共 2741 次贡献、217 个活跃日、周均 52.6，峰值周及峰值次数与 Actions 一致。358 天的日计数一致，七个差异日如下。[公开 Profile](https://github.com/gofurry)

| UTC 日期 | 公开日历 | Actions GraphQL | 单日 Actions PR review |
| --- | ---: | ---: | ---: |
| 2026-04-03 | 0 | 1 | 1 |
| 2026-04-08 | 1 | 0 | 0 |
| 2026-04-15 | 12 | 11 | 0 |
| 2026-04-29 | 12 | 11 | 0 |
| 2026-07-09 | 5 | 4 | 0 |
| 2026-08-06 | 23 | 22 | 0 |
| 2026-08-27 | 19 | 18 | 0 |

公开记录显示，4 月 3 日唯一一项带独立审查摘要的 review 由受限 GraphQL 计入。另六天的 review 均只有行内评论，没有独立审查摘要，公开日历各计一次。这六天的单日 GraphQL review 数都为零。4 月 3 日和 8 日对应同一个 PR。该分类解释此账户此次实测的全部差值，GitHub 对所有账号的计数细节以其 API 实际回传为准。[GitHub GraphQL contributionsCollection](https://docs.github.com/en/graphql/reference/users#contributionscollection) · [GitHub PR review 说明](https://docs.github.com/en/rest/pulls/reviews)

### 正式发布验收

- 首次手动运行完成测试、真实数据生成和发布检查。六张 SVG 与已发布版本一致，因此没有产生机器人提交或连带运行。[正式工作流运行](https://github.com/gofurry/gofurry/actions/runs/46495925240)
- 在隔离的本地 Git 仓库运行了正式发布步骤。仅白名单 SVG 进入机器人提交，重复快照跳过提交，缺少文件或已有暂存改动时终止，分支分叉时普通推送被拒绝并保留远端提交。
- 使用未登录的 Edge 检查了公开 Profile。1440 px 下顶部两卡对齐，下方 Activity 为 800 px，Light 显示绿色，Dark 显示金橙色。390 px 下顶部卡片自动换行，无页面横向溢出。Activity 随容器缩至约 308 px，细节可通过图下的全尺寸入口查看。登录后的主题切换留待维护者确认。
- `actionlint`、六张正式 SVG 的 XML 校验、GitHub Markdown 渲染、README 图片引用和敏感数据检查均通过。

### 维护与恢复

正式工作流失败时先查看对应 Job Summary 及失败步骤。API 暂时不可用时可重新发起手动任务。出现新的数据差异时，按同一完整 UTC 窗口复核受限 GraphQL 聚合与公开日历，再决定是否恢复更新。如需回退正式切换，在一个普通提交中将 README 的统计区块、`profile/` 和 `.github/workflows/grs.yml` 恢复为切换前基线 `3170941` 的对应内容。提交前检查 README 引用完整，并确认没有恢复临时验证工作流。

# Harbor 资产测绘

Harbor 暴露面资产测绘服务。它保存 Harbor 地址、仓库名称、关联公司、关联域名、项目是否公开、是否私有开发、仓库大小（MB/GB）、拉取次数和标签，并支持检索。

采集只调用目标 Harbor 的普通 HTTP API。公开项目的下载按 Docker 匿名拉取取得镜像，并打包成 `docker load` 可用的 tar，保存在程序目录的 `images/`。同一标签已有成品时直接下载该文件。打包结束后删除拉取用的临时层目录。非公开项目，或匿名令牌被拒绝时，不保存、不返回镜像字节。单次不超过 1GB。

资产页分成 Harbor 和 Nexus。Harbor 仍是每个仓库一行。Nexus 资产表每一行是一个仓库，编号由仓库地址决定，同一地址只保留一条。列包括类型、格式、版本策略、地址、在线和状态。这些字段来自该实例 `/service/extdirect` 的 `readReferences`。打不开的地址不会进入资产表。详情页左侧是目录树，右侧是选中节点的 Summary，文件按匿名方式下载。浏览地址 `#browse/browse:{仓库}:{路径}` 解出仓库名和资产路径；示例 `applications` 与 `istio-base/1.1.0/istio-base-1.1.0.tgz` 的下载地址是 `{实例}/repository/applications/istio-base/1.1.0/istio-base-1.1.0.tgz`。下载只使用该仓库自己允许的匿名访问，把文件和 Summary、path 一起写到 `nexus/`。匿名访问被拒绝时返回「目标 Nexus 拒绝访问」，不保存文件字节。单次不超过 1GB。Nexus 测绘使用已保存的 Shodan 和 FOFA 凭据，默认查询分别是 `http.title:"Nexus Repository Manager"` 和 `app="Nexus-Repository-Manager"`，能读到仓库列表的实例才把其中的仓库写入资产表。

## 运行

```bash
export AUTH_PASSWORD
read -rsp '初始管理员密码: ' AUTH_PASSWORD
printf '\n'
go run ./cmd/server
unset AUTH_PASSWORD
```

接口默认监听 `127.0.0.1:8080`。数据保存在 SQLite 数据库 `data/harbor.db`。登录账号和密码也保存在这个库里。首次启动必须通过 `AUTH_PASSWORD` 安全注入至少 8 位的初始密码，并赋予管理员角色；之后启动沿用数据库中已保存的账号和密码。密码不会输出到标准输出或服务日志。登录令牌保存在进程内存里，重启后用同一密码重新登录。设置页可以添加用户和角色。一个用户可以有多个角色，权限取并集。权限包括工作台的总览、资产、制品库、Shodan、FOFA、采集、同步记录、同步日志，以及下载、测绘、导入、删除制品、管理同步队列、配置 API Key、用户与权限。内置角色「管理员」拥有全部权限，「只读」可以查看总览、资产、制品库、同步记录和同步日志。初始账号保持管理员角色，不能删除。至少保留一个管理员。侧栏只显示当前账号可以打开的页面。没有对应权限时，接口返回 403。

前端单独启动，监听 `0.0.0.0:61800`（61000–63000 端口段），浏览器从主机地址访问：

```bash
cd web
npm install
API_ORIGIN=http://127.0.0.1:8080 npm run build
API_ORIGIN=http://127.0.0.1:8080 npm run start
```

登录页左侧为产品标识，右侧填写账号。进入后是浅色侧栏和白色内容区。工作台有总览、资产、制品库、Shodan、FOFA、采集、同步记录和同步日志，配置在设置页。资产页用 Harbor 和 Nexus 两个页签切换。侧栏按当前账号的权限显示这些页面。设置页在有用户与权限时管理用户和角色。资产页每个仓库一行，带序号，按页向服务端取当前页。可按公开状态、私有开发、域名或 IP、公司和标签筛选，搜索同时匹配域名和 IP。表头可排序，拖动表头边缘调整列宽。同步刷新列表时停留在当前页；搜索、筛选、排序和每页条数从第一页开始。行内可以详情、跳转，下载时再选择标签和架构。测绘按钮对已配置且密钥可用的平台检索 Harbor，按平台分页把匹配结果取完，相同地址合并后加入同步队列，由队列读取公开接口。Shodan 页打开时检索框居中，搜索后按每页 20 条显示表格并翻页。每次只向 Shodan 请求一页，翻过这一页才取下一页，最多查看前 500 条。也可以查看统计分面、月度趋势和有限条数的实时流。相同 IP 和端口合并为一条，可导出本页结果并查看主机详情。加入同步队列前，服务端再次核对端口，只有识别为 Harbor 才会入队。FOFA 页同样在未搜索时把查询框居中，搜索后按每页 20 条显示。每次向 FOFA 请求 100 条，翻过这一批才取下一批，最多查看前 500 条。查询使用 FOFA 语法，不限定产品。统计返回总数以及国家、组织和端口分布。相同 IP 和端口合并为一条，可导出本页结果并查看主机详情。加入同步队列前，服务端按该 IP 和端口再查一次，只有仍被识别为 Harbor 才会入队。主机详情和统计各消耗 1000 配额。队列同时读取最多 16 个 Harbor 的公开接口。可以暂停或继续整个队列。暂停后，正在读取的地址回到等待，重启后仍保持暂停。同步日志记下每次完成、失败和停止的时间与原因，在侧栏的同步日志页查看。仓库名中的斜杠按 Harbor 接口编码，某个仓库不存在时其余仓库仍然入库。读取时接受对方出示的证书。证书名称和地址不一致时仍解析仓库。拨号超过 3 秒算超时，并再试一次。HTTPS 端口若返回 HTTP，则用 HTTP 读取同一主机和端口，仓库记在这个 HTTP 地址上。已完成的地址不会重复拉取。同步仍在等待、进行、失败或已停止时，右下角只显示总体进度，可以收起。同步记录和同步日志在侧栏单独打开，按页查看；过长的返回内容收在两行里，点查看看全文。同步记录页可以暂停或继续整个队列，也可以停止或重试单个地址。跳转打开 Harbor 界面的 `/harbor/projects/{项目编号}/repositories/{仓库}/artifacts-tab`。公开项目第一次下载会匿名拉取并写入制品库；之后从 `images/` 读取。未指定架构时，多架构清单选择 linux/amd64。下载时可以改选清单里的其他架构，不同架构分开保存。制品库可以下载或删除这些 tar。非公开项目或匿名令牌被拒绝时，接口回应「目标 Harbor 拒绝访问」，并且不保存镜像字节。Harbor 地址在 443 端口使用 https，在 80 端口使用 http，其余端口在 Shodan 记录包含 TLS 证书时使用 https。导入按钮在资产页，包含 CSV、Shodan、FOFA 和 Hunter。同一 Harbor 地址和仓库再次导入时更新原记录。

## 环境变量

| 变量 | 默认 | 作用 |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8080` | Go 接口监听地址 |
| `DATA_FILE` | `data/harbor.db` | SQLite 数据库 |
| `IMAGE_DIR` | `images` | 制品库目录，存放打包后的 tar |
| `NEXUS_DIR` | `nexus` | Nexus 下载目录，存放资产文件和 Summary |
| `AUTH_USER` | `admin` | 首次初始化时的登录账号 |
| `AUTH_PASSWORD` | 无 | 首次初始化时必填，至少 8 位；请通过安全的环境变量/密钥管理方式注入 |
| `ICP_BASE` | 空 | ICP 备案查询服务原点，空则跳过 |
| `SHODAN_BASE` / `FOFA_BASE` / `HUNTER_BASE` | 各厂商公网地址 | 可改到内部或夹具地址 |
| `API_ORIGIN` | `http://127.0.0.1:8080` | Next.js 转发到 Go 的地址 |

FOFA 需要同时填写 email 和 apikey。Shodan 与 Hunter 需要 apikey。有配置 API Key 权限时，设置页按平台单独保存和检查，并显示已保存的 apikey。每个平台可以填写接口地址，留空时使用官方源。导入请求里另填的值优先使用。未配置时搜索会返回错误，提示先到设置中填写。有用户与权限时，同一页可以添加用户、勾选角色，以及为自定义角色勾选工作台页面和操作。FOFA 单次查询最多返回 10000 条。总数更大时，下一次查询加上 before，取上一窗最早的 lastupdatetime，窗口跨度就是这一窗数据本身的时间范围，取满首次返回的总数即停。单次测绘最多 200 次查询；账户若返回了更小的剩余次数，就停在那个次数。查询间隔约 3 秒。查询过快、响应超时或网关暂时失败时会等一会儿再请求，额度用完则停止。设置页打开后显示账户里能读到的配额。

## CSV

CSV 页面可以下载导入模板。表头为：

`Harbor URL,仓库名称,关联公司,关联域名,项目是否公开,是否私有开发,仓库大小数值,仓库大小单位,拉取次数,标签名称`

关联域名和标签用 `|` 分隔。大小单位只接受 `MB` 或 `GB`。是否私有开发留空时，按「非公开项目为是」写入；单元格有值时以该值为准。表头不符或单位非法会返回错误，并且不会写入已有数据。

## 接口

除 `POST /api/login` 和 `GET /api/health` 外，请求都要带 `Authorization: Bearer <token>`。没有对应权限时返回 403。

- `POST /api/login` 返回 `token`、用户名和权限列表
- `GET /api/me` 返回当前用户名、角色和权限
- `GET /api/users`、`POST /api/users`、`PATCH /api/users/{id}`、`DELETE /api/users/{id}` 管理用户。新建用户的密码至少 8 位，响应不带回密码
- `GET /api/roles`、`POST /api/roles`、`PATCH /api/roles/{id}`、`DELETE /api/roles/{id}` 管理角色。`GET /api/roles` 同时返回权限目录。内置角色不能修改或删除

- `GET /api/assets?q=&host=&limit=&offset=` 按页检索已保存的 Harbor 仓库，q 和 host 都匹配域名与 IP
- `GET /api/assets/{id}` 读取一条 Harbor 仓库
- `GET /api/nexus?q=&limit=&offset=` 按页检索 Nexus 仓库。一条记录是一个仓库，按仓库地址合并
- `GET /api/nexus/{id}` 读取一条仓库记录
- `GET /api/nexus/{id}/browse` 读取该仓库的目录树，节点包含 Summary 和 path
- `GET /api/nexus/{id}/download?path=` 按仓库内容路径匿名下载资产，并保存 Summary 和 path
- `POST /api/nexus/survey` 用已保存的 Shodan 和 FOFA 凭据检索 Nexus Repository Manager。能读到仓库列表的地址才进入资产表
- `POST /api/collect` 按 Harbor URL 采集
- `GET /api/import/template` 下载 CSV 模板
- `POST /api/import/csv` 上传 CSV
- `POST /api/import/search` 预览 Shodan、FOFA 或 Hunter
- `POST /api/import/selected` 只导入勾选的结果
- `POST /api/survey` 只查询已配置且密钥可用的平台，按平台分页把匹配结果取完，按 Harbor 地址合并后返回，不写入资产库
- `POST /api/shodan/search` 按任意查询拉取一页 Shodan 结果，页码不超过 5，相同 IP 和端口合并为一条
- `GET /api/shodan/host?ip=` 查看一台主机的端口详情
- `POST /api/shodan/export` 导出当前结果为 CSV
- `POST /api/shodan/import` 只导入经 Shodan 核对为 Harbor 的端口，一次最多 20 条
- `POST /api/shodan/enqueue` 用同样的核对把 Harbor 放进同步队列，同步阶段不再请求 Shodan
- `POST /api/sync` 把 Harbor 地址放进同步队列，一次最多 20 个；已经在队列中或已完成的地址会被跳过
- `GET /api/sync` 返回等待、进行中、完成、失败、已停止、总数、是否暂停，以及当前正在读取的地址
- `POST /api/sync/stop` 停止一个等待中或正在读取的 Harbor
- `POST /api/sync/retry` 把一个失败或已停止的地址放回队列；不指定地址时放回全部失败和已停止的地址
- `POST /api/sync/pause` 暂停整个队列。正在读取的地址回到等待
- `POST /api/sync/resume` 继续领取等待中的地址
- `GET /api/sync/jobs` 按页返回同步记录，可用 `status`、`limit` 和 `offset` 筛选
- `GET /api/sync/logs` 按页返回同步日志，可用 `status=failed`、`done` 或 `stopped` 筛选，并用 `limit` 和 `offset` 翻页。每条包含时间、地址、结果和原因
- `POST /api/shodan/count` 按查询返回总数和分面，不返回主机
- `POST /api/shodan/trends` 按月返回 Shodan Trends 历史数量
- `POST /api/shodan/stream` 从实时流读取有限条横幅，类型为 custom、ports、countries 或 alert
- `POST /api/fofa/search` 按任意 FOFA 查询拉取一页结果，每页 100 条，页码不超过 5，相同 IP 和端口合并为一条
- `GET /api/fofa/host?ip=` 查看一台主机的端口详情
- `POST /api/fofa/export` 导出当前结果为 CSV
- `POST /api/fofa/stats` 按查询返回总数以及国家、组织和端口分布
- `POST /api/fofa/enqueue` 按 IP 和端口再查一次，只有仍被识别为 Harbor 的地址进入同步队列，一次最多 20 条
- `GET /api/settings` 与 `POST /api/settings` 读取和保存厂商凭据。有配置 API Key 权限时，读取结果包含已保存的 apikey。只有测绘或导入权限时，读取结果只标明凭据是否已配置
- `POST /api/settings/check` 用当前填写或已保存的凭据检查 Shodan、FOFA 或 Hunter
- `GET /api/assets/{id}/detail?tag=` 标签详情
- `GET /api/assets/{id}/jump?tag=` 同一 Harbor 上的跳转地址
- `GET /api/assets/{id}/platforms?tag=` 列出多架构清单里的架构
- `GET /api/assets/{id}/download?tag=&platform=` 取出制品库中的 tar；没有时才拉取并写入 `images/`。platform 为空时选择 linux/amd64
- `GET /api/images` 列出制品库
- `GET /api/images/{id}/download` 下载已保存的 tar
- `DELETE /api/images/{id}` 删除一条制品

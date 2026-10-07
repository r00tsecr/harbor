# Harbor 资产测绘

本地使用的 Harbor 暴露面资产测绘服务。它保存 Harbor 地址、仓库名称、关联公司、关联域名、项目是否公开、是否私有开发、仓库大小（MB/GB）、拉取次数和标签，并支持检索。

采集只调用目标 Harbor 的普通 HTTP API。下载只取目标仓库在不附加凭据时愿意返回的清单字节；对方返回 401 或 403 时不保存、不返回这些字节。

## 运行

```bash
go run ./cmd/server
```

默认监听 `127.0.0.1:8080`，账号由 AUTH_USER 和 AUTH_PASS 环境变量配置，数据文件 `data/assets.json`。登录状态保存在进程内存里，服务重启后需要重新登录。

```bash
cd web
npm install
API_ORIGIN=http://127.0.0.1:8080 npm run build
API_ORIGIN=http://127.0.0.1:8080 npm run start
```

浏览器打开登录页后进入控制台。

## 环境变量

| 变量 | 默认 | 作用 |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8080` | 监听地址 |
| `DATA_FILE` | `data/assets.json` | 资产文件 |
| `AUTH_USER` / `AUTH_PASS` | 无默认值 | 登录账号 |
| `ICP_BASE` | 空 | ICP 备案查询服务原点，空则跳过 |
| `SHODAN_BASE` / `FOFA_BASE` / `HUNTER_BASE` | 各厂商公网地址 | 可改到内部或夹具地址 |
| `API_ORIGIN` | `http://127.0.0.1:8080` | Next.js 转发到 Go 的地址 |

FOFA 需要同时填写 email 和 apikey。Shodan 与 Hunter 需要 apikey。

## CSV

控制台可以下载导入模板。表头为：

`Harbor URL,仓库名称,关联公司,关联域名,项目是否公开,是否私有开发,仓库大小数值,仓库大小单位,拉取次数,标签名称`

关联域名和标签用 `|` 分隔。大小单位只接受 `MB` 或 `GB`。是否私有开发留空时，按「非公开项目为是」写入；单元格有值时以该值为准。表头不符或单位非法会返回错误，并且不会写入已有数据。

## 接口

除 `POST /api/login` 和 `GET /api/health` 外，请求都要带 `Authorization: Bearer <token>`。

- `GET /api/assets?q=` 检索已保存资产
- `POST /api/collect` 按 Harbor URL 采集
- `GET /api/import/template` 下载 CSV 模板
- `POST /api/import/csv` 上传 CSV
- `POST /api/import/search` 用 apikey 预览 Shodan、FOFA 或 Hunter
- `POST /api/import/selected` 只导入勾选的结果
- `GET /api/assets/{id}/detail?tag=` 标签详情
- `GET /api/assets/{id}/jump?tag=` 同一 Harbor 上的跳转地址
- `GET /api/assets/{id}/download?tag=` 下载清单字节

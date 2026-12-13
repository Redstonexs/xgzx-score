# xgzx-score
给学校做的打分系统

这个是一个纯粹使用溜溜梅（LLM）制作的项目，这段话也是你能在项目里看到的唯一一段人写的话。

---

## 项目说明

本项目将原基于 Django + Vue 3 的 [ujn-score](https://github.com/Redstonexs/ujn-score) 移植并重构为 **Go 单二进制服务端 + React / `@radix-ui/themes` 前端**，内置嵌入静态资源，支持 SQLite（开箱即用）与 MySQL。

### 重构与精简亮点

- **单二进制部署**：Go (`chi/v5` + `modernc.org/sqlite` + `excelize` + `go-qrcode`) 通过 `//go:embed` 内嵌编译后的前端资源，不再依赖 Python/Gunicorn/Nginx 多进程架构。
- **统一分数精度与计算逻辑**：使用定点数（分厘 `int64`）与单一统计服务，彻底消除原 `views.py` 与 `sse.py` 重复实现及浮点精度偏差。
- **安全会话认证**：采用 `bcrypt` 密码哈希 + HMAC-SHA256 `HttpOnly` Cookie 会话；移除 URL 明文传密码和硬编码确认码 `jndx`。
- **修复关键逻辑漏洞**：
  - `allow_scoring` 开关与模式锁定在分数模式、投票模式及后端接口均强制校验。
  - SSE 实时推送解除单连接写入超时限制，每次评分/投票/重置/配置变更均立即广播。
  - Excel 明细导出使用真实评委姓名（可选匿名 `评委1..N`），不再泄露评委 UUID Token，并自动清洗过长或含非法字符的 Sheet 名称。
  - 评委端展示真实评委姓名与选手序号，录入分数改为失焦/提交时温和提示，不打断输入。
- **后台精简整合（6 页签 → 4 页签）**：
  - **实时成绩**：概览 KPI、评分总开关、实时 SSE 推送、评委进度矩阵（支持管理员退回重评）、可排序排名与单评委打分明细展开、统一 Excel 报表导出。
  - **项目与选手**：类别/规则管理 + 选手管理 + Excel/批量文本导入（自动识别常见中英文列名别名）。
  - **评委管理**：批量创建（按数量或按姓名列表）、行内启用/禁用、批量项目授权、单/批量二维码 ZIP 导出。
  - **系统设置**：活动标题/副标题、Radix 主题强调色板、Logo 上传、可选二维码基础域名、全局默认规则与一键同步、修改密码及危险操作清空。

## 快速开始

### 1. 构建并运行（单二进制）

```bash
cd frontend && pnpm install && pnpm build && cd ..
go build -o bin/xgzx-score ./cmd/server
./bin/xgzx-score -seed
```

访问：
- 首页：`http://127.0.0.1:8080/`
- 管理后台：`http://127.0.0.1:8080/manage`（首次启动可通过环境变量 `ADMIN_PASSWORD` 指定初始管理员密码；若未设置，程序将自动生成随机初始密码并打印到控制台日志）

### 2. 开发模式

```bash
# 终端 1：启动 Go 后端（监听 :8080）
make seed

# 终端 2：启动 Vite 前端热更新（代理 /api 和 /uploads 到 :8080）
make dev-frontend
```

### 3. 测试

```bash
make test
```

## Docker 部署

```bash
docker compose up -d --build
```

环境变量配置项参考 [.env.example](file:///home/redstone/github/xgzx-score/.env.example)。

## CI 与发布

- **测试 CI**（[.github/workflows/ci.yml](file:///home/redstone/github/xgzx-score/.github/workflows/ci.yml)）：在 `main` 分支 `push` / `pull_request` 或手动触发时自动运行：
  - `frontend`：Node 22 + pnpm 10 安装依赖、执行 `pnpm typecheck` 与 `pnpm build`。
  - `backend`：执行 `go vet ./...`、`go test -v -race -coverprofile=coverage.out ./...` 及静态二进制编译检查。
  - `e2e-smoke`：构建内嵌前端的单二进制文件，校验 `-version` 及实机启动后首页、管理端登录 Cookie、Excel/QR ZIP 导出与 SSE 推送。
  - `docker-build`：验证 `Dockerfile` 镜像可完整构建。
- **发布 CI**（[.github/workflows/release.yml](file:///home/redstone/github/xgzx-score/.github/workflows/release.yml)）：在推送 `v*` 标签（如 `git tag v1.0.0 && git push origin v1.0.0`）或手动触发（可填写 `tag`，留空则从最新 `v*.*.*` 标签自动递增 patch，首个版本为 `v1.0.0`）时运行：
  - `release`：校验前后端并通过 `CGO_ENABLED=0` 交叉编译 `linux/amd64`、`linux/arm64`、`darwin/amd64`、`darwin/arm64`、`windows/amd64` 压缩包与 `checksums.txt`，发布至 GitHub Release。
  - `docker`：构建 `linux/amd64` 与 `linux/arm64` 多架构镜像并推送至 `ghcr.io/<owner>/xgzx-score`；若配置了 `DOCKERHUB_USERNAME` 与 `DOCKERHUB_TOKEN`（及可选变量 `DOCKERHUB_IMAGE`），同时推送至 Docker Hub。

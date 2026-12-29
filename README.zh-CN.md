<div align="center">

# 🫖 红茶账单 · RedTeaBill

**简体中文** · [English](README.md)

**个人与 Homelab 账单、续费与额度管理**。把多云余额与赠金、VPS 月流量、AI 额度、域名到期和机房电费放在一个轻量网页里，也可以按红茶瓶数来计价。

![Go Single Binary](https://img.shields.io/badge/Go-Single%20Binary-00ADD8?style=flat-square&logo=go&logoColor=white)
![React + Fluent UI 2](https://img.shields.io/badge/React-Fluent%20UI%202-C42B1C?style=flat-square&logo=react&logoColor=white)
![SQLite / PostgreSQL](https://img.shields.io/badge/DB-SQLite%20%7C%20PostgreSQL-336791?style=flat-square&logo=postgresql&logoColor=white)
![K8s Restricted PSS](https://img.shields.io/badge/K8s-Restricted%20PSS-326CE5?style=flat-square&logo=kubernetes&logoColor=white)
[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-C42B1C?style=flat-square)](LICENSE)

<br />

<img src="docs/demo-dashboard.png" alt="RedTeaBill 总览大屏" width="100%" />

</div>

## ⚡ 30 秒本地尝鲜

一行命令启动带示例数据的完整演示（默认账号 `admin` / `redteabill123`）：

```bash
docker run --rm -e DEMO_MODE=true -p 8080:8080 ghcr.io/homoland/redteabill:latest
```

## ✨ 主要功能

- **订阅、实付、12 个月现金流预测与年度回顾**
  周期计划和实际扣款分开记录，黑五或年付折扣直接填进实付账单。已付账单锁定当时的结算汇率，待付按实时汇率估算；展示币种也支持设为红茶（`RTB`）。内置 12 个月现金流峰值预测与非月付预备金规划，并支持生成月度 / 年度 **RedTea Wrapped** 回顾与脱敏高清 PNG 分享卡。
- **多云余额、临期赠金与资产同步**
  接入 12 家公有云和边缘平台，同步现金余额、代金券与临期赠金、当月消耗、云上域名和包年包月实例账期。
- **VPS 流量、性价比天梯与节点整合建议**
  原生对接 VirtFusion / Virtualizor 面板，并通过外部只读 Prometheus 补齐周期流量、资源使用率与节点硬件规格，提供跨节点性价比天梯与 AI 节点整合建议。支持双向、出站、入站、单边最大值计费模式与不限流量实例，PromQL 可在网页内直接测试查看采样值。
- **多邮箱账单收件箱与 Webhook 入站**
  支持绑定多个 IMAP 邮箱或通过入站 Webhook 自动收取账单邮件，将 `Notice → Paid → Confirmed` 邮件自动归并到同一生命周期，并推送续费提醒或暂存草稿。
- **AI 助手**
  - **智能录入、批量清洗与草稿箱**：支持文字、`Ctrl+V` 截图和 CSV / Markdown 账单批量识别；手动表单、智能录入、账单邮件、Telegram 与 MCP 提交的记录统一暂存进草稿箱，支持批量审核、批量入账与批量删除。
  - **多轮 AI 操作台与内联图表**：支持多轮自然语言查账并直接渲染内联迷你图表与对比表格，以及变更前后的差异预览与人工确认。
  - **买前推演与好价评估**：提供成交评级、同配置横评与旧机置换方案，并支持在 Telegram 直接转发优惠消息或白名单链接解析评估。
  - **成本巡检、续费评估与告警归因**：按需或定期结合流量、节点用量与阶梯电价排查闲置与重叠；续费前快速评估是否值得续；告警时附带简短根因与建议。
  - **定期摘要与 Telegram 双向 Bot**：定时推送周报或月报；支持在 Telegram 直接发文字、转发优惠或发送截图查账、评估、记账并点击按钮确认。
  - **PromQL 与自定义接口辅助**：自然语言生成并测试 PromQL；粘贴示例 JSON 或 OpenAPI Schema 自动识别自定义 AI 接口字段映射。
  - **内置 MCP Server**：接入外部 AI 客户端与 Agent，用于查账和暂存草稿。
- **域名到期、AI 额度、电费预测与异常告警**
  支持 Spaceship、Dynadot、Sav、Cloudflare 注册商 API 和零密钥 RDAP 到期追踪；汇总 OpenAI、OpenRouter、DeepSeek、硅基流动、Moonshot/Kimi 额度；内置单一、月度阶梯和年度累计阶梯电价与跨档预警，断线时保持上次读数或按静态功率估算。告警覆盖续费倒计时、VPS 流量、临期赠金、云与 AI 消耗增速异常以及电费跨档提醒。
- **全网页配置，单二进制部署**
  Fluent UI 2 暗色/亮色响应式界面，支持 PWA 安装与移动端导航；账号、连接测试、通知与告警规则都在网页操作。敏感凭证 AES-256-GCM 加密存库，兼容 K8s `restricted` PSS，支持 ForwardAuth / OIDC SSO、用户管理、Personal API Token 与按日去重告警。

## 📸 界面预览

<table>
  <tr>
    <td width="50%" align="center">
      <img src="docs/demo-insights.png" alt="AI 成本巡检与多云/模型额度" width="100%" /><br />
      <sub><b>AI 成本巡检与额度概览</b> · 定期巡检、可省金额建议与多云/模型余额</sub>
    </td>
    <td width="50%" align="center">
      <img src="docs/demo-infra.png" alt="用量与资源 · VPS 用量" width="100%" /><br />
      <sub><b>用量与资源 · VPS 用量</b> · 面板与 Prometheus 流量配额、计费模式及节点资源</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="docs/demo-subscriptions.png" alt="订阅与实付账单" width="100%" /><br />
      <sub><b>订阅与实付账单</b> · 周期计划与实付流水解耦，支持优惠与结算汇率锁定</sub>
    </td>
    <td width="50%" align="center">
      <img src="docs/demo-calendar.png" alt="续费现金流日历" width="100%" /><br />
      <sub><b>续费现金流日历</b> · 同屏区分已实付（锁定）与待付预估（实时汇率）</sub>
    </td>
  </tr>
</table>

## 🔌 支持的平台

| 分类 | 支持平台与能力 |
| --- | --- |
| **公有云** | AWS（默认免费 CloudWatch，可选 Cost Explorer / Route 53 域名）、GCP（BigQuery 导出与赠金）、阿里云、腾讯云、华为云、**天翼云（CTYun）**、Azure、**Cloudflare**（付费订阅与 Registrar 域名）、DigitalOcean、Vultr、Linode、Hetzner |
| **VPS 面板** | **VirtFusion**、**Virtualizor**（实例月流量、配额、计费周期与可选实例同步） |
| **域名注册商** | Spaceship、Dynadot、**Sav**、Cloudflare Registrar、零密钥通用 RDAP |
| **模型厂商** | **OpenAI**（按量或预付）、OpenRouter、DeepSeek、硅基流动（SiliconFlow）、Moonshot / Kimi，以及自定义余额与已用接口 |
| **账单收件箱** | 多邮箱 IMAP 与入站邮件 Webhook，自动归并 `Notice → Paid → Confirmed` 账单状态 |
| **电费、流量与通知** | 外部只读 Prometheus（电费、VPS 流量、节点资源与规格）、Telegram Bot（告警、摘要、好价转发与 AI 对话）、通用 Webhook、**MCP Server** |

## 🚀 部署方式

### Docker Compose（推荐）

启动后访问 `http://localhost:8080`，按首次初始化向导创建管理员账号：

```bash
cd deploy && docker compose up -d

# 可选启用 PostgreSQL：
# DB_DRIVER=postgres DB_DSN=postgres://redteabill:changeme-strong-password@postgres:5432/redteabill?sslmode=disable docker compose --profile postgres up -d
```

### Kubernetes

```bash
kubectl apply -k deploy/k8s/
```

默认满足 `restricted` Pod Security Standards（非 root `65532`、只读根文件系统、丢弃全部 Capabilities）。若集群已部署 Prometheus Operator 或 Traefik，可在 `deploy/k8s/kustomization.yaml` 按需启用 `ServiceMonitor`、`PrometheusRule` 和 `IngressRoute`。

### 源码构建

```bash
make build
./redteabill
# 示例数据体验：DEMO_MODE=true ./redteabill
```

## ⚙️ 环境变量与接口

<details>
<summary>展开环境变量参考（<code>internal/config/config.go</code>）</summary>

<br />

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | HTTP 监听地址 |
| `DATA_DIR` | `/data`（或 `./data`） | SQLite 数据库与 `.master.key` 持久化目录 |
| `DB_DRIVER` | `sqlite` | 数据库驱动（`sqlite` \| `postgres`） |
| `DB_DSN` | `<DATA_DIR>/redteabill.db` | SQLite 路径或 PostgreSQL 连接串 |
| `MASTER_KEY` | *（自动生成）* | 加密主密钥（64 位十六进制或口令）；未设置时自动生成 `/data/.master.key` |
| `BASE_CURRENCY` | `CNY` | 初始基准展示币种（支持 `RTB`） |
| `ADMIN_USERNAME` | *（空）* | 可选预创建管理员用户名（留空则走网页初始化向导） |
| `ADMIN_PASSWORD` | *（空）* | 可选预创建管理员密码 |
| `COOKIE_SECURE` | `auto` | 会话 Cookie `Secure` 属性（`auto` \| `true` \| `false`） |
| `METRICS_AUTH_MODE` | `none` | 系统级 `/metrics` 鉴权模式（`none` \| `bearer`） |
| `METRICS_BEARER_TOKEN` | *（空）* | `METRICS_AUTH_MODE=bearer` 时系统级 `/metrics` 要求的令牌 |
| `SSO_MODE` | `disabled` | SSO 模式（`disabled` \| `header` \| `oidc`） |
| `SSO_HEADER_USER` | `Remote-User` | ForwardAuth 用户名请求头 |
| `SSO_HEADER_EMAIL` | `Remote-Email` | ForwardAuth 邮箱请求头 |
| `SSO_TRUSTED_PROXIES` | `127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7` | 允许透传代理与 ForwardAuth 请求头的 CIDR（启用 `SSO_MODE=header` 时建议收窄为反向代理 IP/CIDR） |
| `SYNC_TICK_SECONDS` | `60` | 调度器轮询间隔秒数（最小 `5`） |
| `LOG_LEVEL` | `info` | 日志级别（`debug` \| `info` \| `warn` \| `error`） |
| `DEMO_MODE` | `false` | 空库启动时注入示例演示数据 |

</details>

<details>
<summary>展开 Prometheus <code>/metrics</code> 与 <code>/api/v1/metrics</code> 指标与 OpenAPI 说明</summary>

<br />

指标按职责拆分为两个独立端点以支持多用户隔离：

- **系统级指标（`GET /metrics`）**：受 `METRICS_AUTH_MODE`（`none` / `bearer`）控制，仅暴露实例健康与聚合计数，不含任何用户的账单、账号、域名或密钥信息。
- **用户级账单与额度指标（`GET /api/v1/metrics`）**：严格要求个人 API 令牌（`Authorization: Bearer rtb_...` 或 `X-API-Key: rtb_...`），浏览器会话 Cookie 与 ForwardAuth 请求头均返回 `401 Unauthorized`，严格只返回令牌所属用户的指标。
- **MCP Server（`POST /api/v1/mcp`）**：Streamable HTTP 接口，仅接受 Personal API Token（`rtb_...`），按用户严格隔离并提供查询、草稿暂存与写入工具；可在**设置 → 安全与令牌**直接复制 JSON 配置。
- **SSO 账号无本地密码**：`oidc` / `sso_header` 非本地账号仅允许通过外部单点登录认证，不可设置或使用本地密码；将本地账号切换为 SSO 会清除密码哈希并吊销现有会话。

| 端点 | 指标分组 | 标签 | 说明 |
| --- | --- | --- | --- |
| `/metrics` | `redteabill_*` / `go_*` | `version`, `db_driver`, `status`, `role` | 版本与驱动信息、运行时间、数据库存活、用户/会话/令牌/数据源/汇率聚合计数与 Go 运行时指标 |
| `/api/v1/metrics` | `finops_*` | `currency`, `category`, `name`, `vendor`, `node` | 月度支出与预算、均摊成本、续费倒计时、电费及 VPS 流量（含面板直连与 Prometheus） |
| `/api/v1/metrics` | `cloud_*` | `provider`, `account`, `currency`, `category` | 云账号现金/赠金余额、本月 MTD 支出及数据源同步状态 |
| `/api/v1/metrics` | `domain_*` | `domain`, `registrar` | 域名到期倒计时 |
| `/api/v1/metrics` | `ai_credit_*` | `provider`, `account`, `currency` | AI API 剩余额度 |

REST API 完整规范内嵌于 `/api/v1/openapi.yaml`（离线可用）；`/api/docs` 通过 CDN 加载 Swagger UI，方便在线调试。

</details>

## 许可协议

本项目采用 [MITNC-1.0（MIT + NO CLAUDE License）](LICENSE) 协议（`SPDX-License-Identifier: LicenseRef-MITNC-1.0`）：除 Anthropic, PBC 及其相关系统/模型（包括 Claude）外，任何个人与组织均享有与 MIT 同等的使用、修改、分发与商用权利。

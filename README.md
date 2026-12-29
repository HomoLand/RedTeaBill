<div align="center">

# 🫖 RedTeaBill (红茶账单)

[简体中文](README.zh-CN.md) · **English**

**Self-hosted bills, renewals, and quota tracker for personal and homelab setups.** Track cloud balances & credits, VPS monthly traffic, AI API credits, domain expiries, and homelab power in one lightweight web app (optionally priced in bottles of black tea).

![Go Single Binary](https://img.shields.io/badge/Go-Single%20Binary-00ADD8?style=flat-square&logo=go&logoColor=white)
![React + Fluent UI 2](https://img.shields.io/badge/React-Fluent%20UI%202-C42B1C?style=flat-square&logo=react&logoColor=white)
![SQLite / PostgreSQL](https://img.shields.io/badge/DB-SQLite%20%7C%20PostgreSQL-336791?style=flat-square&logo=postgresql&logoColor=white)
![K8s Restricted PSS](https://img.shields.io/badge/K8s-Restricted%20PSS-326CE5?style=flat-square&logo=kubernetes&logoColor=white)
[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-C42B1C?style=flat-square)](LICENSE)

<br />

<img src="docs/demo-dashboard.png" alt="RedTeaBill Dashboard" width="100%" />

</div>

## ⚡ 30-Second Demo

Launch a pre-populated instance in one command (login: `admin` / `redteabill123`):

```bash
docker run --rm -e DEMO_MODE=true -p 8080:8080 ghcr.io/homoland/redteabill:latest
```

## ✨ Features

- **Separate subscriptions, paid bills, and 12-month cashflow forecasting**
  Recurring plans and actual payments live separately, so promos and annual discounts record cleanly. Paid bills lock their settlement FX rate while upcoming renewals use live FX; display currency can also be set to RedTea (`RTB`). Includes a 12-month cashflow peak forecast with non-monthly sinking fund reserve planning and monthly or annual **RedTea Wrapped** reports with sanitized high-DPI PNG share cards.
- **Multi-cloud balances, expiring credits, and asset sync**
  Covers 12 cloud and edge providers, tracking cash balances, vouchers and credits with expiry tracking, monthly spend, cloud domains, and prepaid instance billing cycles.
- **VPS traffic, cost-efficiency ladder, and node usage**
  Connects to VirtFusion and Virtualizor panels natively and pulls VPS cycle traffic, utilization, and hardware specs from read-only Prometheus. Compares nodes on a cross-node cost-efficiency ladder with an AI consolidation advisor. Supports both, outbound, inbound, and max-side billing modes, unlimited-traffic plans, and inline PromQL testing with live sample previews.
- **Multi-IMAP billing inbox & inbound webhook**
  Connects multiple IMAP mailboxes or inbound email webhooks to capture billing emails automatically, merging `Notice → Paid → Confirmed` updates into one lifecycle with renewal reminders and draft staging.
- **AI assistant**
  - **Smart Entry, bulk import & Drafts**: Parse text, `Ctrl+V` receipts, or bulk CSV/Markdown statements at once, and stage entries from AI, manual forms, billing emails, Telegram, or MCP into Drafts for batch review, apply, and delete.
  - **Sleepy Copilot with inline visuals**: Multi-turn natural-language ledger Q&A with inline mini-charts and comparison tables, plus bill logging, deal checks, and guided edits with diff confirmation.
  - **Upgraded What-If deal evaluator**: Scores prospective purchases with deal grading, peer comparisons, and trade-in plans across your current fleet, and parses forwarded offers or allowlisted deal links directly in Telegram.
  - **Cost insights, renewal advisor & alert attribution**: On-demand or scheduled optimization audits across traffic, node usage, and electricity; pre-renewal verdicts; concise root-cause notes on triggered alerts.
  - **Periodic digest & Telegram Bot**: Scheduled weekly or monthly summaries plus bidirectional Telegram chat for Q&A, deal evaluation, and screenshot billing with button confirmation.
  - **PromQL & custom API assist**: Generate and test PromQL from plain language, and auto-map custom AI balance or usage APIs from sample JSON or OpenAPI specs.
  - **Built-in MCP Server**: Connect external AI clients and agents to query your ledger or stage drafts.
- **Domains, AI credits, electricity, and anomaly alerts**
  Registrar APIs (Spaceship, Dynadot, Sav, Cloudflare) plus zero-key RDAP expiry checks; OpenAI, OpenRouter, DeepSeek, SiliconFlow, and Moonshot/Kimi balances; flat, monthly tiered, and annual cumulative tiered electricity tariffs with jump-tier prediction, last-known-good hold, and static wattage fallback. Alerts cover renewal countdowns, VPS traffic, expiring credits, cloud/AI spend-velocity spikes, and electricity tier jumps.
- **Web-configured, single Go binary**
  Responsive Fluent UI 2 Dark/Light interface with installable PWA support and mobile-friendly navigation. Accounts, connection tests, notifications, and alert rules are all managed in the browser. Credentials are encrypted with AES-256-GCM; supports K8s `restricted` PSS, ForwardAuth/OIDC SSO, user management, Personal API Tokens, and daily-dedup alerts.

## 📸 Screenshots

<table>
  <tr>
    <td width="50%" align="center">
      <img src="docs/demo-insights.png" alt="AI Cost Insights & Cloud/AI Balances" width="100%" /><br />
      <sub><b>AI Cost Insights &amp; Cloud/AI Balances</b> · Periodic audits &amp; multi-cloud/AI quota overview</sub>
    </td>
    <td width="50%" align="center">
      <img src="docs/demo-infra.png" alt="Usage & Quotas · VPS Traffic" width="100%" /><br />
      <sub><b>Usage &amp; Quotas · VPS Traffic</b> · Panel + Prometheus quotas, billing modes &amp; node resources</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="docs/demo-subscriptions.png" alt="Subscriptions & Actual Bills" width="100%" /><br />
      <sub><b>Subscriptions &amp; Actual Bills</b> · Recurring plans decoupled from real payments with locked FX</sub>
    </td>
    <td width="50%" align="center">
      <img src="docs/demo-calendar.png" alt="Cashflow Renewal Calendar" width="100%" /><br />
      <sub><b>Cashflow Renewal Calendar</b> · Paid bills (locked) alongside pending renewal estimates (live FX)</sub>
    </td>
  </tr>
</table>

## 🔌 Supported Integrations

| Category | Providers & Capabilities |
| --- | --- |
| **Cloud** | AWS (free CloudWatch default, opt-in Cost Explorer & Route 53 Domains), GCP (BigQuery export & credits), Aliyun, Tencent, Huawei, **CTYun**, Azure, **Cloudflare** (paid subscriptions & Registrar domains), DigitalOcean, Vultr, Linode, Hetzner |
| **VPS Panels** | **VirtFusion**, **Virtualizor** (monthly traffic, quotas, billing periods & optional instance sync) |
| **Registrars & RDAP** | Spaceship, Dynadot, **Sav**, Cloudflare Registrar, zero-key universal RDAP |
| **Model Providers** | **OpenAI** (usage-only or prepaid), OpenRouter, DeepSeek, SiliconFlow, Moonshot / Kimi, plus custom balance and usage endpoints |
| **Billing Inbox** | Multi-account IMAP & inbound email webhook with automatic `Notice → Paid → Confirmed` merging |
| **Power, Traffic & Alerts** | Read-only Prometheus (electricity, VPS traffic, node resources & specs), Telegram Bot (alerts, digests, forwarded offers & AI chat), Webhook, **MCP Server** |

## 🚀 Deployment

### Docker Compose (Recommended)

Open `http://localhost:8080` after startup for the first-run admin setup wizard:

```bash
cd deploy && docker compose up -d

# Optional PostgreSQL backend:
# DB_DRIVER=postgres DB_DSN=postgres://redteabill:changeme-strong-password@postgres:5432/redteabill?sslmode=disable docker compose --profile postgres up -d
```

### Kubernetes

```bash
kubectl apply -k deploy/k8s/
```

Enforces `restricted` Pod Security Standards by default (non-root `65532`, read-only root filesystem, all capabilities dropped). Uncomment `ServiceMonitor`, `PrometheusRule`, or Traefik `IngressRoute` in `deploy/k8s/kustomization.yaml` as needed.

### Build from Source

```bash
make build
./redteabill
# Try with sample data: DEMO_MODE=true ./redteabill
```

## ⚙️ Environment Variables & API

<details>
<summary>Expand runtime configuration reference (<code>internal/config/config.go</code>)</summary>

<br />

| Variable | Default | Description |
| --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | HTTP listen address |
| `DATA_DIR` | `/data` (or `./data`) | Persistent directory for SQLite DB and `.master.key` |
| `DB_DRIVER` | `sqlite` | Database driver (`sqlite` \| `postgres`) |
| `DB_DSN` | `<DATA_DIR>/redteabill.db` | SQLite path or PostgreSQL connection string |
| `MASTER_KEY` | *(auto-generated)* | Secret encryption key (64-hex or passphrase); auto-creates `/data/.master.key` if unset |
| `BASE_CURRENCY` | `CNY` | Initial base display currency (supports `RTB`) |
| `ADMIN_USERNAME` | *(empty)* | Optional bootstrap admin username (otherwise use Web setup wizard) |
| `ADMIN_PASSWORD` | *(empty)* | Optional bootstrap admin password |
| `COOKIE_SECURE` | `auto` | Session cookie `Secure` flag (`auto` \| `true` \| `false`) |
| `METRICS_AUTH_MODE` | `none` | System `/metrics` auth mode (`none` \| `bearer`) |
| `METRICS_BEARER_TOKEN` | *(empty)* | Bearer token required for system `/metrics` when `METRICS_AUTH_MODE=bearer` |
| `SSO_MODE` | `disabled` | SSO mode (`disabled` \| `header` \| `oidc`) |
| `SSO_HEADER_USER` | `Remote-User` | ForwardAuth username header |
| `SSO_HEADER_EMAIL` | `Remote-Email` | ForwardAuth email header |
| `SSO_TRUSTED_PROXIES` | `127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7` | CIDRs trusted to pass proxy/ForwardAuth headers (narrow to your reverse-proxy IP/CIDR when using `SSO_MODE=header`) |
| `SYNC_TICK_SECONDS` | `60` | Scheduler tick interval in seconds (min `5`) |
| `LOG_LEVEL` | `info` | Structured log level (`debug` \| `info` \| `warn` \| `error`) |
| `DEMO_MODE` | `false` | Seed realistic sample data on an empty DB |

</details>

<details>
<summary>Expand Prometheus <code>/metrics</code> &amp; <code>/api/v1/metrics</code> groups &amp; OpenAPI notes</summary>

<br />

Metrics are split into two endpoints for multi-user isolation:

- **System metrics (`GET /metrics`)**: Guarded by `METRICS_AUTH_MODE` (`none` or `bearer`). Exposes instance telemetry only — zero user billing, account, domain, or secret data.
- **Per-user billing &amp; quota metrics (`GET /api/v1/metrics`)**: Strictly requires a Personal API Token (`Authorization: Bearer rtb_...` or `X-API-Key: rtb_...`). Session cookies and ForwardAuth headers return `401 Unauthorized`. Returns strictly the token owner's own metrics.
- **MCP Server (`POST /api/v1/mcp`)**: Streamable HTTP endpoint accepting only Personal API Tokens (`rtb_...`), strictly isolated per user with read, draft-staging, and write tools. Copyable JSON client config is available under **Settings → Security**.
- **SSO-only non-local accounts**: Accounts configured with `oidc` or `sso_header` authenticate exclusively via SSO and cannot set or sign in with a local password. Switching a local user to SSO clears their password hash and revokes active sessions.

| Endpoint | Group | Labels | Description |
| --- | --- | --- | --- |
| `/metrics` | `redteabill_*` / `go_*` | `version`, `db_driver`, `status`, `role` | Build info, uptime, DB ping, aggregate user/session/token/source/FX counts, Go runtime |
| `/api/v1/metrics` | `finops_*` | `currency`, `category`, `name`, `vendor`, `node` | Monthly spend/budget, amortized costs, renewal countdowns, electricity, VPS traffic (panels + Prometheus) |
| `/api/v1/metrics` | `cloud_*` | `provider`, `account`, `currency`, `category` | Cloud cash/credit balances, MTD spend, and billing source sync status |
| `/api/v1/metrics` | `domain_*` | `domain`, `registrar` | Domain expiration countdown |
| `/api/v1/metrics` | `ai_credit_*` | `provider`, `account`, `currency` | Remaining AI API credit balances |

The complete OpenAPI spec is embedded locally at `/api/v1/openapi.yaml` (works air-gapped); `/api/docs` loads Swagger UI from CDN for interactive browsing.

</details>

## License

Licensed under [MITNC-1.0 (MIT + NO CLAUDE License)](LICENSE) (`SPDX-License-Identifier: LicenseRef-MITNC-1.0`) — MIT permissions for everyone except Anthropic, PBC and its associated systems/models (including Claude).

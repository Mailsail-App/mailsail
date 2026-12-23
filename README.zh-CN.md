<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/logo-dark.svg">
    <img src="docs/brand/logo.svg" alt="Mailsail" width="300">
  </picture>
</p>

<p align="center">
  <b>为你的团队提供邮件、日历、通讯录和文件，用你自己的域名。</b><br>
  开源。一条命令即可自托管，也能作为托管服务运营。
</p>

<p align="center">
  <a href="https://github.com/Mailsail-App/mailsail/releases"><img alt="Release" src="https://img.shields.io/github/v/release/Mailsail-App/mailsail?include_prereleases&label=release"></a>
  <a href="https://github.com/Mailsail-App/mailsail/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/Mailsail-App/mailsail/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-blue"></a>
</p>

<p align="center">
  <a href="README.md">English</a> · <b>简体中文</b>
</p>

---

> [!NOTE]
> **0.2.0 是早期版本。** 下面列出的功能都已可用并经过测试，但在 1.0 之前
> 难免有粗糙之处，也可能有不兼容的改动。

## 功能

**邮件**
- 通过 SMTP 收信；25 端口被封时，也可以通过 Amazon SES、Resend 或
  Cloudflare Email Routing 收信。
- 通过 SMTP 中继、Amazon SES、Resend 或 Postmark 发信，支持重试、退信处理、
  屏蔽名单和发送限额。
- SPF、DKIM、DMARC 校验，垃圾邮件过滤，会话视图，收信规则，自动回复，
  以及全文搜索（支持中文和日文）。
- 从 Google Takeout（邮件、日历、通讯录和网盘）、.mbox、.eml、.ics 和 .vcf
  文件，或任意 IMAP 服务器导入。

**邮件之外**
- 日历：邀请、共享日历、提醒；忙闲查询和“查找空闲时间”；会议室（邀请即预订，
  冲突自动拒绝）；通讯录。两者都能与任何 CalDAV / CardDAV
  客户端同步。
- 网盘：文件和文件夹可以分享给同事或群组（可查看或可编辑），有“与我共享”
  视图，也支持分享链接和回收站。
- 群组，可兼作邮件列表；邮箱委托，代发的邮件带 `Sender:` 标明实际发信人。
- 预约页：工作区以外的人可以直接预约你的时间。
- 网页版内置 AI 助手（Anthropic 或任何兼容 OpenAI 的模型，用你自己的密钥），
  还有 MCP 服务器，让 Claude、ChatGPT 等 AI 工具在你授权的范围内使用邮件和日历。

**客户端**
- 快速的网页版，支持 12 种语言：英语、简体中文、繁体中文、日语、韩语、德语、
  西班牙语、法语、意大利语、巴西葡萄牙语、俄语和土耳其语；即使没有打开标签页也能收到新邮件通知（Web Push，
  内容加密到浏览器）。
- 原生 iPhone、Android 和 Mac 应用，支持推送通知。推送经过一个不持有你任何
  密钥的中继。下载：[App Store](https://apps.apple.com/app/id6846182663)、
  [Google Play](https://play.google.com/store/apps/details?id=app.mailsail.android)、
  [mailsail.app/download](https://mailsail.app/download)（Mac）。
- 提供 IMAP 和 SMTP，可用任何邮件客户端（Apple Mail、Outlook、Thunderbird
  等）收发信，只需邮箱地址和应用专用密码即可自动配置。
- 提供 [JMAP](https://jmap.io) 接口，供其他邮件客户端和脚本使用。

**管理**
- 工作区、成员、带 DNS 检查的域名、邮箱和别名。
- 登录方式：密码、两步验证码、通行密钥（passkey）和应用专用密码；也可以通过
  任何 OpenID Connect 身份提供商单点登录，并用 SCIM 2.0 同步成员和群组。
- 安全策略：强制两步验证、全工作区开关分享链接和邮箱委托、拦截外发邮件中的
  银行卡号和身份证号等内容规则、一键让成员在所有设备上退出登录。
- 邮件保留规则和法律保全（legal hold），可将保全的邮件导出为 mbox。
- 内置备份与恢复、工作区导出、审计日志、Prometheus 指标和链路追踪。
- 单个 Go 二进制加 PostgreSQL。百万封邮件的邮箱，列表 6 毫秒、搜索不到
  300 毫秒；空闲时内存约 60 MB（[测试数据](docs/performance.md)）。

## 快速开始

需要 Docker。先克隆仓库：

```bash
git clone https://github.com/Mailsail-App/mailsail.git && cd mailsail
```

用发布的镜像启动 Mailsail 和 PostgreSQL：

```bash
MAILSAIL_IMAGE=ghcr.io/mailsail-app/mailsail:0.2.0 docker compose up -d
```

打开 http://localhost:8080 ，安装向导会创建你的工作区和第一个账号。然后在
**管理 → 域名** 中添加你的域名，并按页面列出的内容配置 DNS 记录。收发邮件、
TLS、备份和升级等其余内容见[自托管指南](docs/self-hosting.md)。

去掉 `MAILSAIL_IMAGE=…` 则会从源码构建镜像。

## 部署

| 部署到 | 方式 |
| --- | --- |
| 自己的服务器 | 如上用 Docker Compose：[自托管指南](docs/self-hosting.md) |
| Kubernetes | `helm install mailsail oci://ghcr.io/mailsail-app/charts/mailsail --version 0.2.0`：[Chart 说明](deploy/helm/mailsail/README.md) |
| Zenavo | [![Deploy on Zenavo](https://zenavo.app/deploy-button.svg)](https://zenavo.app/deploy?image=ghcr.io/mailsail-app/mailsail:0.2.0) [指南](docs/zenavo.md) |
| Cloudflare | [![Deploy to Cloudflare](https://deploy.workers.cloudflare.com/button)](https://deploy.workers.cloudflare.com/?url=https://github.com/Mailsail-App/mailsail/tree/main/deploy/cloudflare) [指南](docs/cloudflare.md) |
| 其他环境 | [Releases 页面](https://github.com/Mailsail-App/mailsail/releases)提供 Linux 和 macOS 二进制，以及镜像 `ghcr.io/mailsail-app/mailsail`（amd64、arm64） |

Zenavo 和 Cloudflare 都无法在 25 端口收信，所以在这两个平台上邮件通过
Cloudflare Email Routing 进来。点按钮之前请先读对应的指南：你需要准备一个
PostgreSQL 数据库、一个主密钥，部署后还有几步设置。

## 文档

文档目前只有英文版。

| 主题 | |
| --- | --- |
| 运行 | [自托管](docs/self-hosting.md) · [配置项](docs/configuration.md) · [故障排查](docs/troubleshooting.md) · [投递报告](docs/deliverability.md) · [性能](docs/performance.md) · [发版](docs/releasing.md) |
| 平台 | [Zenavo](docs/zenavo.md) · [Cloudflare](docs/cloudflare.md) · [Kubernetes](deploy/helm/mailsail/README.md) |
| 使用 | [网页版](docs/web-client.md) · [导入邮件](docs/importing.md) · [日历和通讯录](docs/calendars.md) · [网盘](docs/drive.md) · [群组和委托](docs/groups.md) · [手机和 Mac 应用](docs/mobile.md) · [邮件客户端（IMAP 和 SMTP）](docs/imap.md) · [Webhook](docs/webhooks.md) |
| 管理 | [管理页面、成员、别名和审计日志](docs/admin.md) · [AI 助手](docs/ai.md) · [单点登录和 SCIM](docs/sso.md) · [安全策略](docs/security-policies.md) · [保留和法律保全](docs/compliance.md) |
| 二次开发 | [JMAP：给客户端和脚本](docs/jmap.md) · [MCP：给 AI 工具](docs/mcp.md) · [托管服务与控制面 API](docs/hosting.md) |

## 开发

需要：Go（版本见 `go.mod`）、Node 24 和 pnpm、Docker。

```bash
make test              # 单元测试
make test-integration  # 加上集成测试（PostgreSQL 和 MinIO 跑在容器里）
make e2e               # Playwright：网页版和 JMAP 库，对接完整的服务器
make cover             # 全部测试，并检查覆盖率门槛
make lint vuln         # vet、staticcheck、eslint、tsc、govulncheck、pnpm audit
make test-perf         # 性能指标测试（约 15 分钟）
make build             # 内置网页版的二进制 -> bin/mailsail
```

带热更新的网页版开发服务器（API 请求转发到 :8080 上的服务器）：

```bash
pnpm --dir web dev
```

<details>
<summary>目录结构</summary>

| 路径 | 内容 |
| --- | --- |
| `cmd/mailsail` | 主程序：`serve`、`migrate`、`admin`、`backup`、`restore`、`healthcheck` |
| `internal/` | 服务端模块（mail、jmap、auth、calendar、drive、api、db、storage 等） |
| `migrations/` | SQL 迁移，打包进二进制 |
| `web/` | React + TypeScript 网页版；`web/e2e/` 是端到端测试 |
| `apps/` | 原生 iPhone、Android 和 Mac 应用，以及共享的 Swift 代码 |
| `pushrelay/` | 官方应用使用的推送中继 |
| `deploy/` | Docker Compose 文件、Helm chart、Cloudflare Workers |
| `docs/` | 用户和运维文档 |

</details>

## 参与贡献

欢迎提交 issue 和 pull request。请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md)；
贡献需签署[贡献者许可协议（CLA）](CLA.md)。

## 许可证

[AGPL-3.0](LICENSE)。Mailsail 的名称和标志不随代码一起授权。

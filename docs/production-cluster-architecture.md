# StarNexus 生产架构与发布手册

## 当前架构拓扑

生产环境采用 **VPS006 单机主业务 + 同机数据库，S4 异地热备与备份仓库** 的精简架构（无独立公网数据库节点）：

| 节点 | SSH / IP | 职责与核心服务 |
| --- | --- | --- |
| **VPS006**（主生产） | `ssh VPS006` / `45.67.218.37` | 唯一对外承接节点：`xingyuapi-new-api`（`NODE_TYPE=master`，`127.0.0.1:3010->3000`）、`starnexus-desktop-auth`（`NODE_TYPE=slave`，`127.0.0.1:3002->3000`）、同机 `starnexus-postgres`（PG 18，`127.0.0.1:5432`）与 `starnexus-redis`（Redis 8，`127.0.0.1:6379/1`）、宿主机 Nginx（`127.0.0.1:8080` / `:3000`）、Cloudflare Tunnel（`starnexus-vps006-cloudflared`）、节点监控代理 `starnexus-node-monitor`（路由 key `s1`，展示名 `VPS006`）、邮件服务栈（`mail.dkby.com`：Postfix + Dovecot + Rspamd + Certbot 自动续期） |
| **S4**（异地灾备） | `ssh starnexus-s4` / `85.155.178.254` | 异地数据库热备与冷备仓库（路由 key `s4`，`type=database`）：通过受限加密 SSH 隧道（`starnexus-vps006-db-tunnel.service` 转发 `127.0.0.1:15432` / `16379`）运行 `starnexus-s4-postgres`（Hot Standby，`127.0.0.1:5432`）与 `starnexus-s4-redis`（Replica，`127.0.0.1:6379`），接收 `/srv/starnexus-s4-db/backups/` 异地备份，并运行 `starnexus-node-monitor` 上报至 `https://dkby.com/api/node-monitor/report` |

### 流量与安全边界
- **公网入口**：`dkby.com`、`www.dkby.com`、`api.dkby.com`、`gateway.dkby.com`、`vps006-origin.dkby.com` → Cloudflare Tunnel → VPS006 Nginx `127.0.0.1:8080`：
  - 默认业务与控制台 → `127.0.0.1:3010`（`xingyuapi-new-api`）
  - `/desktop-login`、`/api/desktop/*` → `127.0.0.1:3002`（`starnexus-desktop-auth`）
  - `/static/` 404 回退至 `/var/www/starnexus-legacy`；`/downloads/starnexus-keytool/*` 经 `keytool-downloads/starnexus-keytool.conf` 302 跳转
- **数据库隔离**：VPS006 与 S4 的 `5432`、`6379` 均仅监听 `127.0.0.1`（及 VPS006 内网 `starnexus-net`），禁止公网暴露；S4 仅通过受限密钥 + `permitopen` 隧道拉取复制流。
- **同机共存服务约束**：VPS006 上 `cli2api-manager`（`80`/`443`、`127.0.0.1:4510`、`wrapper-manager-vps006`、`site-router-vps006`）与 WireGuard `:4600` 保持独立运行，发布或维护 Nginx 时仅修改 `/etc/nginx/sites-available/starnexus` 与 `mail-dkby-acme`，不得改动 `cli2api-manager`。

---

## 生产配置目录

- **VPS006 工作目录**：`/www/wwwroot/starnexus/`
  - `docker-compose.data.yml`：`starnexus-postgres`、`starnexus-redis`（网络 `starnexus-net`）
  - `docker-compose.app.yml`：`xingyuapi-new-api`、`starnexus-desktop-auth`
  - `docker-compose.tunnel.yml`：`starnexus-vps006-cloudflared`
  - `docker-compose.monitor.yml`：`starnexus-node-monitor`
  - `.env` / `.env.local` / `.env.redis` / `.env.monitor`：服务器实机管理（权限 `600`），**严禁用仓库历史 `.env.prod*` 覆盖**
- **S4 灾备目录**：`/srv/starnexus-s4-db/`
  - `docker-compose.yml`：`starnexus-s4-postgres`、`starnexus-s4-redis`
  - `docker-compose.monitor.yml`：`starnexus-node-monitor`
  - `backups/`：从 VPS006 同步的逻辑备份归档

---

## 发布与回滚流程（仅 VPS006）

1. 在独立检出目录完成开发、测试与差异检查（保留其他工作区未提交内容）。
2. 提交并推送至 `main`，等待 `.github/workflows/docker-image-main.yml` 构建推送完成；生产节点不执行源码构建。
3. 记录目标完整提交 SHA 与镜像 digest（生产固定使用 `sha-<完整SHA>` / `@sha256:<digest>`，不追随浮动 `main`）。
4. 在 **VPS006** 备份 `/www/wwwroot/starnexus/docker-compose.app.yml`，拉取目标镜像并核对 `org.opencontainers.image.revision` 与 `RepoDigests`。
5. 仅更新 `docker-compose.app.yml` 中 `services.new-api.image` 为固定 `@sha256:<digest>`，执行单服务平滑重建：
   ```sh
   cd /www/wwwroot/starnexus && docker compose -f docker-compose.app.yml up -d --no-deps --force-recreate --pull never -t 20 new-api
   ```
6. 验收 `xingyuapi-new-api` 为 `healthy`，且 `http://127.0.0.1:3010/api/status` 与 `https://dkby.com/api/status` 返回 `success: true` 及目标 `main-<7位SHA>` 版本。
7. **回滚**：恢复备份的 `docker-compose.app.yml`（原 `@sha256:<digest>`）并执行同一条 `up -d --no-deps --force-recreate --pull never -t 20 new-api` 命令。涉及数据库 schema 变更需另行评估，不可直接套用无迁移回滚。

---

## 备份与容灾机制

- **实时物理与内存热备**：VPS006 → S4（`replicator_s4`，`max_slot_wal_keep_size = 4GB` 防止从库失联撑爆主库磁盘；Redis `8.12` 实时主从同步）。
- **定时逻辑备份与异地同步**：VPS006 `/etc/cron.d/starnexus-pg-backup` 调度 `/usr/local/bin/starnexus-pg-backup.sh`：
  - **每日 03:15（`core`）**：导出除大日志表（`logs`、`upstream_account_events`、`prompt_audit_logs`）外的全量核心数据，本地保留 14 天。
  - **每周日 04:00（`full`）**：全库 `pg_dump -Fc`，保留最近 2 份。
  - 每次备份完成后自动通过受限 SSH 密钥 `rsync --delete` 同步至 S4 `/srv/starnexus-s4-db/backups/`。

---

## 只读排查命令

```sh
# VPS006 应用与数据库状态
ssh VPS006 'docker ps --format "table {{.Names}}\t{{.Status}}"'
ssh VPS006 'docker logs --since 10m xingyuapi-new-api'
ssh VPS006 'docker exec starnexus-postgres psql -U postgres -d starnex -c "SELECT usename, state, pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn) AS lag_bytes FROM pg_stat_replication;"'

# S4 热备与备份状态
ssh starnexus-s4 'systemctl is-active starnexus-vps006-db-tunnel.service && docker exec starnexus-s4-postgres psql -h 127.0.0.1 -U postgres -d starnex -tAc "SELECT pg_is_in_recovery();"'
ssh starnexus-s4 'ls -lh /srv/starnexus-s4-db/backups/'
```

凭据、DSN 密码、SSH 私钥、Enrollment Token 与 Tunnel Token 不得写入文档、提交或日志。

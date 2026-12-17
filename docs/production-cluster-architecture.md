# StarNexus 生产架构与发布手册

## 当前架构拓扑

生产环境采用 **VPS006 单机主业务 + 同机数据库，S4 异地热备与备份仓库** 的精简架构（无独立公网数据库节点）：

| 节点 | SSH / IP | 职责与核心服务 |
| --- | --- | --- |
| **VPS006**（主生产） | `ssh VPS006` / `45.67.218.37` | 唯一对外承接节点：`xingyuapi-new-api`（`NODE_TYPE=master`，`127.0.0.1:3010->3000`）、`starnexus-desktop-auth`（`NODE_TYPE=slave`，`127.0.0.1:3002->3000`）、同机 `starnexus-postgres`（PG 18，`127.0.0.1:5432`）与 `starnexus-redis`（Redis 8，`127.0.0.1:6379/1`）、宿主机 Nginx（`127.0.0.1:8080` / `:3000`）、Cloudflare Tunnel（`starnexus-vps006-cloudflared`）、节点监控代理 `starnexus-node-monitor`（路由 key `s1`，展示名 `VPS006`）、邮件服务栈（`mail.dkby.com`：Postfix + Dovecot + Rspamd + Certbot 自动续期） |
| **S4**（异地灾备） | `ssh starnexus-s4` / `85.155.178.254` | 异地数据库热备与冷备仓库（路由 key `s4`，`type=database`）：通过受限加密 SSH 隧道（`starnexus-vps006-db-tunnel.service` 转发 `127.0.0.1:15432` / `16379`）运行 `starnexus-s4-postgres`（Hot Standby，`127.0.0.1:5432`，`max_standby_streaming_delay=30min`、`hot_standby_feedback=on`）与 `starnexus-s4-redis`（Replica，`127.0.0.1:6379`），由 S4 备库直接执行定时逻辑备份、拉取 VPS006 配置归档及每周恢复演练，并运行 `starnexus-node-monitor` 上报至 `https://dkby.com/api/node-monitor/report` |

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
  - `backups/core/`、`backups/full/`：仅存放 `.dump` 备份文件（供 `starnexus-node-monitor` 统计最近备份）
  - `config-backups/`：从 VPS006 拉取的配置加密归档（`.tar.gz`，权限 `600`）
  - `dr-meta/{core,full,config,restore-test}/`：SHA-256 manifest、`roles-*.sql` 与恢复演练报告
  - 执行脚本与调度：`/usr/local/lib/starnexus-dr/backup_ops.py` 与 `/etc/systemd/system/starnexus-dr-*.{service,timer}`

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

- **实时物理与内存热备（主力切换链路）**：VPS006 → S4（`replicator_s4`，`max_slot_wal_keep_size = 4GB` 防止从库失联撑爆主库磁盘；Redis `8.12` 实时主从同步）。主库不再承担定时 `pg_dump`，全部逻辑备份与演练在 S4 Hot Standby 上以 `Nice=10`、`IOSchedulingClass=idle`、`UMask=0077` 运行（不配置 S4 独立容灾告警邮件）。
- **S4 定时备份与自动恢复演练**：由 `/usr/local/lib/starnexus-dr/backup_ops.py` 统一执行，内置 `/var/lock/starnexus-dr.lock` 互斥锁、`/srv < 15 GiB` 磁盘空间熔断、`pg_restore --list` 校验（`TABLE DATA > 0`）、`pg_dumpall --roles-only` 全局角色导出与 SHA-256 manifest 校验（S4 宿主机时区为 UTC，以下均按 CST 触发）：
  - **每小时（`starnexus-dr-backup-core.timer`）**：导出除大日志表（`public.logs`、`public.upstream_account_events`、`public.prompt_audit_logs`）外的核心数据至 `backups/core/`，保留 24 小时内全部 + 最近 14 个 CST 自然日每日最新 1 份。
  - **每 6 小时（`starnexus-dr-backup-config.timer`，00:15 / 06:15 / 12:15 / 18:15 CST）**：通过受限 SSH 密钥执行 VPS006 `/usr/local/bin/starnexus-export-config.sh` 拉取应用/Nginx/Tunnel/邮件配置包至 `config-backups/`，保留 24 小时内全部 + 最近 14 个 CST 自然日每日最新 1 份。
  - **每周日 04:00 CST（`starnexus-dr-backup-full.timer`）**：全库 `pg_dump -Fc` 至 `backups/full/`，保留最新 2 份。
  - **每周六 04:30 CST（`starnexus-dr-restore-test.timer`）**：启动独立隔离 `postgres:18-alpine` 容器（`--network none`）实际恢复最新 `core` 备份及角色定义，并校验 `users`、`tokens`、`channels`、`options`、`routing_nodes` 行数 `> 0`。

### 逻辑备份标准恢复流程

- 线上 `starnex` 库有 `31` 张表共 `361` 个列保留了历史迁移遗留的 `pg_attribute.attoptions = {pg_attver=...}`（标准 PG 18.6 `pg_dump` 导出核心表 DDL 时会附带 `326` 条 `ALTER TABLE ONLY ... SET (pg_attver=...)`），直接执行原生 `pg_restore --exit-on-error` 会报错中止。因此需使用 S4 封装命令（内部在 `COPY` 数据块外自动过滤 `SET (pg_attver=...)`，再经 `psql -v ON_ERROR_STOP=1` 严格导入，且会拒绝向只读备库写入）：

```sh
ssh starnexus-s4 'python3 /usr/local/lib/starnexus-dr/backup_ops.py restore \
  --dump /srv/starnexus-s4-db/backups/core/<dump文件名>.dump \
  --roles /srv/starnexus-s4-db/dr-meta/core/roles-latest.sql \
  --container <可写目标PG容器名> \
  --db starnex \
  --create-db \
  --yes-apply'
```

- **标准只读校验 / 紧急恢复前测试**：禁止手动 `UPDATE pg_catalog.pg_attribute` 修改线上系统目录；需要恢复到独立容器验证或临时应急时直接指定新建的可写 `postgres:18-alpine` 容器即可。

---

## 只读排查命令

```sh
# VPS006 应用与数据库状态
ssh VPS006 'docker ps --format "table {{.Names}}\t{{.Status}}"'
ssh VPS006 'docker logs --since 10m xingyuapi-new-api'
ssh VPS006 'docker exec starnexus-postgres psql -U postgres -d starnex -c "SELECT usename, state, pg_wal_lsn_diff(pg_current_wal_lsn(), replay_lsn) AS lag_bytes FROM pg_stat_replication;"'

# S4 热备、定时备份与恢复演练状态
ssh starnexus-s4 'systemctl is-active starnexus-vps006-db-tunnel.service && docker exec starnexus-s4-postgres psql -h 127.0.0.1 -U postgres -d starnex -tAc "SELECT pg_is_in_recovery();"'
ssh starnexus-s4 'systemctl list-timers --all | grep starnexus-dr'
ssh starnexus-s4 'ls -lh /srv/starnexus-s4-db/backups/core /srv/starnexus-s4-db/backups/full /srv/starnexus-s4-db/config-backups'
ssh starnexus-s4 'cat /srv/starnexus-s4-db/dr-meta/core/latest-core.json /srv/starnexus-s4-db/dr-meta/restore-test/latest-restore-test.json'
```

凭据、DSN 密码、SSH 私钥、Enrollment Token 与 Tunnel Token 不得写入文档、提交或日志。

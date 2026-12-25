[English](operations.md) | 简体中文

# 运维

已部署服务端的日常运行：改配置、账户、备份、恢复、升级与回滚。
初次部署见 [deploy.zh-CN.md](deploy.zh-CN.md)；端口、反代与 DNS
拓扑见 [deploy-reference.zh-CN.md](deploy-reference.zh-CN.md)。

## 之后再改配置

向导收集的一切都可以之后在控制台修改：以 **admin** 登录，打开
**Settings**（`/settings`），使用 **Reconfigure the server**。向导
预填当前值；凭证字段保持为空（"already configured — leave empty
to keep"），机密永不回显，空提交保留已存值。Apply 重写
`data/config.json`、记录审计并重启服务端；重新登录后直接落在进度
页面（saved → restarting → issuing → ready/failed）。

邮箱与 CA 步骤兼任**证书颁发机构切换**：预设下拉框覆盖 Let's
Encrypt 生产与 staging、**Google Trust Services**（生产与测试）、
**ZeroSSL**（粘贴 ZeroSSL 控制台 Dashboard → Developers → ACME
生成的 EAB Key ID 与 HMAC key）与 **SSL.com**——后三者都需要
external account binding（GTS 的 EAB 凭证可经 `gcloud publicca`
免费获取；SSL.com 是付费 CA）——以及任意自定义 ACME directory；
所有预设的 directory URL 均自动填好。切换 CA 会在重启时向新
directory 重新注册 ACME 账户；已有证书仍有效，续期改走新 CA。

**修改域名**会使所有既有隧道主机名失效——隧道位于
`<random>.<domain>` 之下，旧主机名及其 DNS 记录不再生效。既有
隧道保留记录，但客户端必须在新域名下重建隧道。确认页会在应用前
再次重复这一警告。

**重签服务端证书**：Settings 还有一个手动 **Reissue the
certificate now** 按钮（仅 `ISSUER=acme`）——切换 CA 或证书被吊销
后有用。它经任务队列签发且不中断服务：旧证书保持在线，直到新
证书安装到位。

## 生产环境的管理控制台

生产 compose 把控制台放在 `:9090`（已发布），使用**账户登录**——
无 token。首次访问 `/setup` 创建 admin 账户并进入配置向导（见
[admin-console.zh-CN.md](admin-console.zh-CN.md) 的"账户与 setup
向导"）。

- 保持 9090 防火墙受限，或在 override 文件里发布为
  `127.0.0.1:9090:9090` 使其只被本机进程访问；否则经 SSH 隧道
  访问。
- 控制台自身监听为明文 HTTP。若经网络访问，请在前面终结 TLS
  （nginx/Caddy 等反代加证书）。
- 账户：`admin`（全部权限，含用户管理）、`operator`（隧道操作 +
  所有视图）、`viewer`（只读）。admin 在 `/users` 页面管理。
- override 文件里设 `ADMIN_LISTEN=off` 可彻底移除控制台。
- 向导写入的 `data/config.json`（权限 0600）保存 DNS 凭据——把它
  当机密对待：它在 `data/` 内，下文备份一节已覆盖该目录。

**忘了 admin password？** 先停服务端（最干净），再在容器内：
`opentunnel-server reset user [-all] [-yes]`。账户清零后 setup
向导重新打开，下一个注册者即新 admin。reset 命令与 SQLite 存储
安全共存（WAL + busy timeout），与服务端短暂并行可容忍，但推荐
停 → 重置 → 启动。

## 备份与恢复

所有持久化数据都在 `./data/`：SQLite 数据库
（`data/opentunnel.db`，WAL 模式）、setup 向导的
`data/config.json`（权限 0600，保存 DNS provider 凭据），以及仅
`ISSUER=local` 下的本地 CA。`ISSUER=acme` 下数据库还额外保存
ACME 账户密钥（未设置 `ACME_ACCOUNT_KEY_JWK` 时首次使用自动生成
的 P-256 JWK）：

- **数据库泄露等于 ACME 账户密钥泄露。** 拿到它的人可以在 ACME
  provider 处以你的账户行事（请求/吊销你账户的证书）。备份保持
  0600 权限，绝不提交或上传到无保护的地方；宿主机上的 `data/`
  同样对待。
- **丢失数据库即丢失全部签发状态**：隧道、已存 CSR、ACME 账户
  密钥、任务。已签发的证书在客户端仍有效至到期，但服务端无法再
  续期（新数据库从新 ACME 账户开始）。请定期备份。

### 备份（管理台一键操作——主路径）

以 **admin** 登录管理控制台，打开 **备份** 页面（`/backups`）：
点击 **创建备份**，服务端即对数据库做一致性在线快照
（`VACUUM INTO`，不停机），写入
`data/backups/<时间戳>-opentunnel.db`，随后列出快照并
提供 **下载** 链接——用浏览器即可把文件带离服务器。最多保留最近
**5** 份快照（创建新快照时删除最旧的）。这是推荐路径：无需
shell、无需额外容器，任何有浏览器的 NAS 都能用。

输出目录（以及每一份下载到本地的快照）不要放在任何公开或同步的
位置——数据库泄露等于 ACME 账户密钥泄露（见上方警告）。

### 备份（服务端脚本——定时任务备选）

需要定时或完全无人值守的备份时，服务端脚本仍然可用：

```sh
scripts/backup.sh          # 写出 data-backups/<timestamp>-opentunnel.db
```

脚本在临时容器里用 sqlite3 的 `.backup` 命令，因此即使服务端正在
写入（WAL），快照也是一致的。日常使用优先选择管理台的备份页；
需要 cron 任务在无人点击的情况下执行快照时才用本脚本。

### 恢复

```sh
docker compose -f docker-compose.prod.yml stop server
# 替换数据库并清掉遗留 WAL 边车文件
mv data/backups-copy.db data/opentunnel.db      # 要恢复的快照
rm -f data/opentunnel.db-wal data/opentunnel.db-shm
docker compose -f docker-compose.prod.yml up -d server
```

恢复早于当前数据库的快照会把隧道身份与签发状态回滚到那一时刻；
客户端保留本地身份并重新 attach，快照中记录为已签发的证书照常
续期。

### 数据目录权限

镜像以**非 root 用户**（`app`，Alpine 系统账户，uid/gid 100——如
果对你的部署有影响，可用 `docker compose -f
docker-compose.prod.yml exec server id` 核实）运行服务端。容器在
bind mount 里创建的文件属主就是这个 uid，因此在宿主机上：

- 若 `data/` 对 uid 100 不可写，启动前执行一次
  `chown -R 100:100 data`（恢复备份后同样如此）；
- 否则无需任何手工 `chown`。

与属主无关地，把 `data/` 与 `data-backups/` 限制为运行 Docker
Compose 的用户：`chmod 700 data data-backups`，备份保持 `0600`
（备份脚本对自己的输出已这样做）。

## 升级与回滚

管理控制台的 Settings 页可以**检查新版本**（尽力而为地查询
GitHub releases API）；升级动作本身仍在服务器上按下面的步骤
执行。镜像仓库与 tag 固定见
[deploy-reference.zh-CN.md](deploy-reference.zh-CN.md#镜像与版本固定)。

### 升级

```sh
# 1. 先备份——强制。升级可能应用 SQLite schema 迁移，备份是
#    数据唯一的回滚路径。可在管理台备份页点"创建备份"，或运行：
scripts/backup.sh

# 2. 切到新版本：把 compose 文件（或 override）里固定的 tag 改为
#    新版本，然后拉取新镜像
docker compose -f docker-compose.prod.yml pull

# 3. 重建容器
docker compose -f docker-compose.prod.yml up -d server

# 4. 观察启动与签发
docker compose -f docker-compose.prod.yml logs -f server
```

### Schema 迁移

存储层使用带版本的迁移（`internal/store/store.go`）：
`schema_migrations` 表记录已应用版本，每次启动按序应用未完成的
迁移（现有版本 1–6；第 6 版为证书任务表新增了 directory 列；
全部是增量式——新表/新列，无重写）。重开已
迁移的数据库是空操作。迁移**只向前**：没有 down migration。至今
二进制回滚没有出过问题，只因迁移都是增量式——旧二进制读新
schema 对未来迁移不保证可用。这就是第 1 步备份是强制项的原因：
若 schema 迁移后必须撤销升级，恢复迁移前的数据库快照。

### 回滚

```sh
# 1. 停止并回退镜像：把 compose 文件（或 override）里固定的 tag
#    改回上一个 release，然后
docker compose -f docker-compose.prod.yml stop server
docker compose -f docker-compose.prod.yml pull

# 2. 若失败版本迁移过 schema（看日志里的 "migration"），恢复升级
#    前的数据库快照（见上文"备份与恢复"）；否则跳过。
rm -f data/opentunnel.db-wal data/opentunnel.db-shm   # 仅恢复时需要
cp data-backups/<timestamp>-opentunnel.db data/opentunnel.db

# 3. 再次启动
docker compose -f docker-compose.prod.yml up -d server
```

---

返回 [deploy.zh-CN.md](deploy.zh-CN.md)。

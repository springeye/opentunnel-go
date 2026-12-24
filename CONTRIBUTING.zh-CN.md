# 参与 opentunnel-go 开发

感谢你有意为本项目做贡献！本项目是上游 blind-TLS 隧道服务端的单二进制 Go 重实现，欢迎外部 PR。

## 报告 Bug 与提出功能建议

- **Bug：** 使用 bug report 模板创建 GitHub issue。请尽量附上版本号、部署方式（本地 CA 还是 ACME）以及相关日志。安全漏洞请**不要**开公开 issue，参见 [SECURITY.zh-CN.md](SECURITY.zh-CN.md)。
- **功能建议：** 使用 feature request 模板创建 GitHub issue，说明你想解决的问题。

## 开发环境

本项目是标准 Go 1.27、仅用标准库、禁用 CGO（SQLite 走纯 Go 驱动）。以下检查命令与 CI 完全一致。

```sh
go vet ./...
CGO_ENABLED=0 go test ./... -count=1
gofmt -l .   # 必须无输出——gofmt 是强制要求
```

### 使用容器运行（可选）

如果不想在本地安装 Go，可以在容器里执行同样的检查：

```sh
docker compose run --rm test go vet ./...
docker compose run --rm test go test ./...
```

### Pebble 端到端 ACME 测试

ACME 端到端测试基于 [Pebble](https://github.com/letsencrypt/pebble)，使用外部账户绑定，并通过 `pebble-challtestsrv` 完成 DNS-01。这些测试**由环境变量控制**：未设置 `PEBBLE_URL` 和 `CHALLTESTSRV_URL` 时自动跳过。CI 在 host 网络上先启动两个服务再跑测试：

```sh
# 按 CI 的方式启动服务，然后：
PEBBLE_URL=https://localhost:14000/dir \
CHALLTESTSRV_URL=http://localhost:8055 \
ACME_CA_BUNDLE="$PWD/testdata/pebble-tls-cert.pem" \
go test ./internal/acme/ -run TestPebble -count=1 -v
```

服务的具体启动命令见 `.github/workflows/ci.yml`。

## 提交说明

使用英文 [Conventional Commits](https://www.conventionalcommits.org/) 前缀：`feat:`、`fix:`、`docs:`、`ci:`、`chore:`、`refactor:`、`test:`、`perf:`。

## PR 流程

1. Fork 仓库并创建功能分支。
2. 进行修改，保持改动聚焦；行为变化时补充或更新测试。
3. 运行 `go vet ./...`、`gofmt` 和完整测试套件，全部通过（与 CI 相同的命令）。
4. 使用 PR 模板向 `main` 发起 Pull Request。

提交 PR 即表示你同意自己的贡献按本项目的 [MIT 许可证](LICENSE) 分发（本项目不引入 DCO/CLA，以此声明代替签核）。

## 协议与互操作性改动

上游 `docs/protocol.md` 是线路协议的唯一真源。如果你的改动涉及协议或互操作性：

- 保持实现与官方客户端兼容。
- 同步更新兼容性向量（`spec/` 中的向量套件，位于 `spec/vectors/`）。
- 在 PR 描述中说明偏差（如有）及对应的上游参考。

## 许可证

参与贡献即表示你同意自己的贡献按覆盖本项目的 [MIT 许可证](LICENSE) 授权。

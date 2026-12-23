# opentunnel-go

Go reimplementation of the [anomalyco/opentunnel](https://github.com/anomalyco/opentunnel)
blind-TLS tunnel server. Work in progress — see `AGENTS.md` for the
milestone plan and development workflow.

## Quick start

```sh
docker compose up -d server
curl http://localhost:8080/health
```

Run tests (containerized):

```sh
docker compose run --rm test go test ./...
```

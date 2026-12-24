# Contributing to opentunnel-go

Thank you for considering contributing! This project is a single-binary
Go reimplementation of the upstream blind-TLS tunnel server. External
pull requests are welcome.

## Reporting bugs and proposing features

- **Bugs:** open a GitHub issue using the bug report template. Include
  the version, deployment mode (local CA vs. ACME), and logs where
  relevant. For security vulnerabilities, do **not** open a public
  issue — see [SECURITY.md](SECURITY.md).
- **Feature requests:** open a GitHub issue using the feature request
  template and describe the problem you are trying to solve.

## Development setup

The project is standard Go 1.27, stdlib-only, with CGO disabled
(SQLite via a pure-Go driver). The checks below are exactly what CI
runs.

```sh
go vet ./...
CGO_ENABLED=0 go test ./... -count=1
gofmt -l .   # must print nothing — gofmt is mandatory
```

### Running with containers (optional)

If you prefer not to install Go locally, you can run the same checks
in a container:

```sh
docker compose run --rm test go vet ./...
docker compose run --rm test go test ./...
```

### Pebble end-to-end ACME tests

The ACME end-to-end tests run against
[Pebble](https://github.com/letsencrypt/pebble) with external account
binding and DNS-01 via `pebble-challtestsrv`. They are **gated on
environment variables**: when `PEBBLE_URL` and `CHALLTESTSRV_URL` are
not set, the tests skip automatically. CI starts both services on the
host network before running the suite:

```sh
# start the services as CI does, then:
PEBBLE_URL=https://localhost:14000/dir \
CHALLTESTSRV_URL=http://localhost:8055 \
ACME_CA_BUNDLE="$PWD/testdata/pebble-tls-cert.pem" \
go test ./internal/acme/ -run TestPebble -count=1 -v
```

See `.github/workflows/ci.yml` for the exact service startup commands.

## Commit messages

Use English [Conventional Commits](https://www.conventionalcommits.org/)
prefixes: `feat:`, `fix:`, `docs:`, `ci:`, `chore:`, `refactor:`,
`test:`, `perf:`.

## Pull request process

1. Fork the repository and create a feature branch.
2. Make your changes; keep them focused. Add or update tests when
   behavior changes.
3. Run `go vet ./...`, `gofmt`, and the full test suite; all must pass
   (the same commands CI runs).
4. Open a pull request against `main` using the PR template.

By opening a pull request, you agree that your contribution is
licensed under the project's [MIT License](LICENSE) (in lieu of a DCO
or CLA, this project does not require sign-off).

## Protocol and interoperability changes

The upstream `docs/protocol.md` is the source of truth for the wire
protocol. If your change affects the protocol or interoperability:

- Keep the implementation compatible with the official client.
- Update the compatibility vectors (`spec/` vector suites, under
  `spec/vectors/`) to match.
- Explain the deviation (if any) and the upstream reference in the PR
  description.

## License

By contributing, you agree that your contributions will be licensed
under the [MIT License](LICENSE) that covers this project.

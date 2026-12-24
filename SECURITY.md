# Security Policy

## Supported versions

| Version | Supported |
| ------- | --------- |
| 1.0.x   | yes       |
| < 1.0   | no        |

## Reporting a vulnerability

Please report security vulnerabilities through **GitHub's private
vulnerability reporting**: open the repository's **Security** tab and
click **"Report a vulnerability"**.

Do **not** report security issues through public GitHub issues,
discussions, or pull requests.

We aim to acknowledge reports within a few days and will work with
you on a fix and coordinated disclosure.

## Scope

The following are generally **not** considered vulnerabilities of
this project:

- Misconfiguration of a self-hosted deployment (exposing the admin
  console publicly, weak passwords, publishing the local CA
  certificate together with the private key, etc.).
- The inherent nature of the local CA issuer: certificates it signs
  are only trusted by clients that were explicitly given the local CA
  certificate. That is by design, not a flaw.
- Vulnerabilities in upstream dependencies that are not reachable
  through this project's interfaces; report those upstream.

When in doubt, report privately and we will help triage.

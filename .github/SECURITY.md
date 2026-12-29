# Security Policy

## Supported Versions

Security fixes are applied to the latest `master` branch and active container builds.

| Version | Supported |
| --- | --- |
| `master` (`0.2.x`) | Yes |
| `< 0.2.0` | No |

## Reporting a Vulnerability

**Do not open a public GitHub issue for security vulnerabilities.**

Report vulnerabilities privately via [**GitHub Security Advisories**](https://github.com/mgummich/train-delay-buddy/security/advisories/new):

1. Include affected component (`backend`, `frontend`, `nginx`, or `docker-compose.yml`).
2. Provide reproduction steps or a proof-of-concept request.
3. Describe potential impact (e.g., ownership bypass, SSRF, rate-limit evasion, XSS).

We acknowledge reports within **48 hours** and coordinate remediation before public disclosure.

## Security Architecture

For details on device-scoped ownership (`X-Install-Id` 404 IDOR defense), Valkey fixed-window rate limiting, idempotency-key scoping, Nginx CSP headers, unprivileged read-only containers, and CI SAST gates (`gitleaks`, `gosec`, `semgrep`, `govulncheck`, `CodeQL`), see [docs/explanation/security-model.md](../docs/explanation/security-model.md).

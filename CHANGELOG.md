# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Read-only checks for 1Panel site compatibility and shared certificates before enabling delivery.
- First-action filters for the seven-day activation funnel and per-item cost sources in monthly reviews.
- Certificate workspace with guided issuance, site health, scoped retries, ALB takeover and activity history. Existing certificate and automation links remain available.
- Delivery plans for Aliyun CDN, DCDN and OSS custom domains, a gated 1Panel workflow, chat notifications, an independent watchdog and read-only Linux agent checks.
- Administrator reports for activation, retention, delivery quality, incidents and sampled managed account changes. Cost and pricing scenarios do not charge users.

### Fixed
- Treat multiple or missing ALB defaults as unavailable binding evidence while keeping origin and public TLS results.
- Replay queued events past the first 100 updates and reconnect slow consumers before the stream skips an event.

### Upgrade
- Upgrade both services together from v1.1.2. Back up PostgreSQL and retain the encryption key before migrations 028–046. Upgrading from v2.0.0-rc.1 to v2.0.0-rc.2 applies only migration 046. Existing cost entries and review snapshots retain their original amounts without inferred sources. See the [upgrade and restore guide](docs/operations/upgrade-v2.md).

## [1.1.2] - 2026-12-15

### Fixed
- Check uploaded Aliyun certificates with `GetUserCertificateDetail` and `CertFilter=true`. Stop synchronization if the lookup fails or returns an unexpected ID, preventing duplicate uploads on API errors.
- Clarify how to investigate a duplicate certificate name in the console.

### Upgrade
- Both services can upgrade from v1.1.1 without database migrations. The cloud account needs permission for `yundun-cert:GetUserCertificateDetail`.

## [1.1.1] - 2026-12-15

### Fixed
- Build the console on the runner's native architecture and install Alpine runtime dependencies for each target. Check both image builds in pull requests without emulation.
- Use v1.1.1 for both services when upgrading from v1.0.0. The v1.1.0 image set was incomplete.

## [1.1.0] - 2026-12-15

### Added
- Certificate and site health overview, guided setup, bilingual controls and mobile layouts.
- One-step renewal and site binding, ALB reconciliation, optional public HTTPS verification and rollback to a previous valid certificate.
- Expiry reminders at 30, 15, 7, 3 and 1 day remaining and on expiry. Renewal and deployment incidents include recovery notifications.
- Operational metrics, audit improvements and PostgreSQL integration tests for upgrades and certificate delivery.

### Fixed
- Fixed automatic renewal scheduling and added bounded retries for transient errors.
- Reuse uploaded certificates across listeners and skip redundant listener updates.

### Upgrade
- Back up PostgreSQL and retain the encryption key before applying migrations 024–027. Review automatic site bindings before startup. Reconciliation may replace a manually changed ALB default certificate.
- See the [database upgrade notes](docs/operations/database.md) and [certificate lifecycle guide](docs/product/certificate-lifecycle.md).

## [1.0.0] - 2026-09-15

### Added
- Initial release of CertFlow
- ACME protocol support for certificate issuance (Let's Encrypt)
- DNS-01 challenge validation via Alibaba Cloud DNS
- Support for single domain, multi-SAN, and wildcard certificates
- Automatic certificate renewal scheduler
- PostgreSQL-based persistent job queue with retry logic
- Certificate deployment to Alibaba Cloud ALB/SLB
- AES-256-GCM encryption for all sensitive data
- Next.js + React + HeroUI 3.0 management interface
- Comprehensive execution tracking and audit logs
- Manual and automatic DNS validation modes
- Cloud credential versioning and rotation support
- Docker Compose for local development

### Security
- All private keys and credentials encrypted at rest
- Envelope encryption support for production deployments
- Minimum permission validation for cloud credentials
- Audit logging for all sensitive operations

### Documentation
- Comprehensive DESIGN.md architecture documentation
- Apache License 2.0
- Contributing guidelines
- Code of conduct
- Security policy

## Release Notes

### Version Numbering

CertFlow follows [Semantic Versioning](https://semver.org/):
- **MAJOR** version for incompatible API changes
- **MINOR** version for backward-compatible functionality additions
- **PATCH** version for backward-compatible bug fixes

### Support Policy

- Latest release receives active support and security updates
- Previous minor version receives security updates for 6 months
- Older versions are not supported

---

[Unreleased]: https://github.com/jaysonwu524/certflow/compare/v1.1.2...HEAD
[1.1.2]: https://github.com/jaysonwu524/certflow/compare/v1.1.1...v1.1.2
[1.1.1]: https://github.com/jaysonwu524/certflow/compare/v1.1.0...v1.1.1
[1.1.0]: https://github.com/jaysonwu524/certflow/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/jaysonwu524/certflow/releases/tag/v1.0.0

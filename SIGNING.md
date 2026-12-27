# Code signing policy

Current GitHub-release binaries are **unsigned**, so SmartScreen may warn on
first run (**More info → Run anyway**). Verify downloads against the SHA-256
hashes published with each GitHub release.

- Latest v0.2.0: amd64 `e7dd65f14e1674ca5a29adf5b813badf8a4b2536f5409ac9856651e0ea08b605`, arm64 `e705669f1ea896065362b4a05083b1967dd6ab5887569842f94517a9c4ebe663`.
- Author/reviewer/approver: Shifat Masud (https://github.com/shifatmasud), maintainer. MFA required for all team members.
- Only WinPod binaries built from this repository in GitHub Actions are released. Every release needs manual approval before publishing.

## Signing status

- **SignPath Foundation: declined 2026-12-27.** The free code-signing
  application (submitted 2026-12-26) was declined because the project does
  not yet show enough public trust/visibility signals (stars, forks,
  contributors, external articles/discussions). We will reapply after
  broader recognition; do not treat this as a safety verdict on the code.
- **Microsoft Store (MSIX): the free path forward.** Individual developer
  registration is free and Microsoft re-signs MSIX packages after
  certification, so Store installs get no SmartScreen or unknown-publisher
  warning and no purchased certificate is needed. Packaging, listing copy
  and the submission plan live in `packaging/msix/`.
- Paid routes (Azure Artifact Signing, Certum Open Source, OV certificates)
  are parked: WinPod is free-only until that changes.

---
name: 'Pushes to main release automatically'
description: 'Every push to main tags a version and starts a Release unless it only touches paths-ignored files'
metadata:
  type: project
  modified: 2026-12-04
---

Every push to rbonweb/sub2api main runs .github/workflows/fork-release.yml: it tags the next patch version and dispatches Release, which builds binaries and publishes the ghcr.io/rbonweb/sub2api image. Pushes that only touch .claude/**, docs/** or any .md file are paths-ignored and cut no release; workflow_dispatch releases by hand.

**Why:** on 2026-12-04 a memory-only commit (69b6a72a2, .claude/memory/) pushed to main auto-tagged v0.2.31 and started a Release.
**How to apply:** before pushing or merging to main, check the changed paths. A push of code or workflow files releases. A memory-only or docs-only push should not. Merges of upstream syncs release as intended. Release needs allow_version_mismatch=true because this fork never commits a VERSION bump; fork-release.yml sets it.

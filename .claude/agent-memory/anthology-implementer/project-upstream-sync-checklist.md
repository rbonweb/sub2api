---
name: 'Upstream sync checklist for the sub2api fork'
description: 'What to verify when merging upstream/main into rbonweb/sub2api, and how to run CI checks in Docker'
metadata:
  type: project
  modified: 2026-12-04
---

Sync by plain merge of upstream/main. Fork-owned files: .github/workflows/fork-release.yml, release.yml (upstream owns it now; fork sets allow_version_mismatch from fork-release.yml), update_service.go, Dockerfile, embed_on.go, HomeView/LoginView/AuthLayout/router title, gateway_anthropic_plain_api.go and its hooks in gateway_upstream_request.go, gateway_anthropic_passthrough.go, gateway_count_tokens.go. After the merge, git diff origin/main HEAD on those files must show only upstream additions.

**Why:** the fork never commits a VERSION bump, and upstream Release rejects a tag whose committed VERSION differs unless allow_version_mismatch is set.
**How to apply:** run backend unit tests with golang:1.27.4 (go test -tags=unit ./...), integration tag, go vet, golangci-lint v2.14.0 (install it in the container; a script file avoids the github.com command guard), and frontend make test-frontend in node:24 with pnpm 9. Run backend and frontend containers one after another: concurrent runs cause 10s vitest timeouts. origin/main may advance during the task (the shared remote refs update), so re-check it before pushing.

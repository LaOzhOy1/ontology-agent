# Multi-Tenant Production Acceptance Checklist

> Date: 2026-08-21
> Environment verified: `dev-109`, database `alita_agent`
> Local acceptance ports: web `19641`, mock API `19642`

This is the engineering handoff entry point. Items marked complete have code and
automated verification. Release-window items are intentionally separate because
the new image and Kubernetes manifest have not been applied to the cluster.

## 1. Verification Baseline

- [x] `make check`
- [x] `go build ./...`
- [x] `git diff --check`
- [x] Frontend tests: 159 passing
- [x] Kubernetes manifest: `kubectl apply --dry-run=client`
- [x] MySQL migrations `000001` through `000005`: applied and clean
- [x] Full MySQL integration suite passed against `dev-109`
- [x] Tenancy reconciliation reports `healthy: true` and zero anomalies
- [x] Runtime cleanup dry-run completed without deleting rows
- [x] User deletion dry-run completed without exposing DSN or credentials

Cluster command setup:

```sh
DSN="$(kubectl --kubeconfig /Users/zhuzi/Downloads/config \
  -n dev-109 get secret ontofly-mysql \
  -o jsonpath='{.data.dsn}' | base64 --decode)"
DSN="${DSN/ido-mysql.dev-109.svc:3306/10.99.109.9:3306}"
```

Common gates:

```sh
make check
go build ./...
git diff --check
ONTOAGENT_MYSQL_DSN="$DSN" make test-integration
ONTOAGENT_MYSQL_DSN="$DSN" go run ./cmd/migrate \
  -database mysql -command status
ONTOAGENT_MYSQL_DSN="$DSN" go run ./cmd/reconcile-tenancy
```

## 2. Implemented Scope

### Tenant Foundation and Agents

- [x] `user`, `admin`, and `platform_admin` role enforcement
- [x] Immutable organization/user scope from authenticated context
- [x] Hidden `404` behavior for cross-tenant resource access
- [x] Tenant-owned Agent resource and version model
- [x] Platform-only system Agent mutation routes
- [x] Transactional publish, optimistic locking, and audit events
- [x] Builder MCP JWT identity and request ID propagation

### Durable Chat and Builder

- [x] Tenant-scoped Chat and Builder Thread CRUD
- [x] Durable message/Turn history and keyset pagination
- [x] Atomic user message, assistant placeholder, and queued Run creation
- [x] `client_request_id` idempotency
- [x] One active Run per conversation
- [x] Definition version pinning
- [x] SSE terminal-state persistence
- [x] HITL Snapshot and conversation-specific Resume
- [x] Lease heartbeat, stale recovery, and late-worker fencing
- [x] Browser refresh/history/archive flows on desktop and mobile
- [x] Browser localStorage stores only selection and unsent draft

### Runtime Tenancy

- [x] MySQL authority for Session Messages, Chat Variables, Snapshots, and Trace
- [x] Organization/user/conversation/Run scope propagated through workflow
- [x] User/admin/platform-admin Trace ACL
- [x] Production routes close global Resume and Session bypasses
- [x] Bounded runtime cleanup with dry-run default
- [x] Configurable Trace and Audit retention
- [x] Cleanup preserves durable Chat/Builder正文

### Admin and Governance

- [x] Organization Agent, Chat, and Builder metadata list routes
- [x] Audit event list route
- [x] Admin cross-organization access hidden as `404`
- [x] Platform admin requires explicit organization
- [x] Admin reads write request-correlated audit events
- [x] Admin conversation lists do not expose message正文
- [x] User-data deletion command is dry-run by default
- [x] Apply deletion is transactional and anonymizes retained audit actors

### Quotas

- [x] Active Chats per user
- [x] Active Builder Threads per user
- [x] Daily Runs per user
- [x] Messages per conversation
- [x] Message, metadata, and Snapshot byte limits
- [x] Stable `413 payload_too_large`
- [x] Stable `429 quota_exceeded`
- [x] Invalid quota environment values fail API startup
- [x] MySQL named locks serialize checks across API replicas
- [x] Quota rejection leaves no half-written Run/message/Turn
- [x] Eight concurrent repository instances produce one allowed Chat at limit 1

### Observability and Privacy

- [x] `/metrics` endpoint
- [x] Active/running/waiting Run gauges
- [x] Run duration count/sum and failure count
- [x] Idempotency, auth denial, quota denial, and stale recovery counters
- [x] Logger redacts token, JWT, API key, password, DSN, content, and prompt fields
- [x] Audit metadata excludes JWT, credentials, and conversation正文
- [x] Reconciliation command reports counts and ownership anomalies

### Production Packaging

- [x] API image includes migration, cleanup, user deletion, and reconciliation CLIs
- [x] API Deployment configured for two replicas
- [x] Rolling update with zero unavailable replicas
- [x] Migration initContainer
- [x] PodDisruptionBudget
- [x] Cleanup CronJob with bounded batches and explicit retention
- [x] Quota configuration declared in deployment
- [x] Production business persistence does not use Agent/Session/Trace/Snapshot file stores
- [x] Nginx proxies Chat, Builder, Agent, Run, log, and admin routes

## 3. Focused Acceptance Cases

Run or inspect these cases during code review:

1. Retry the same Chat and Builder `client_request_id` three times. Expect one
   Run and two persisted records.
2. Send two different requests concurrently to one conversation. Expect one
   active Run and `409 active_run_exists` for the other.
3. Use user-b credentials with user-a IDs. Get/List/Archive/Send/Resume must
   return hidden `404`.
4. Force message and metadata limits below the payload size. Expect `413` and
   unchanged Run/message counts.
5. Force active-conversation or daily-Run limits. Expect `429` and no partial
   writes.
6. Expire a worker lease, recover the Run, then submit from the old owner.
   Expect `interrupted` and a fenced late completion.
7. Run cleanup with retention enabled. Verify runtime rows are candidates while
   Chat/Builder正文 remains.
8. Run user deletion dry-run, compare counts, then apply in a test organization.
   Verify user resources are removed and audit actors are anonymized.
9. Run reconciliation with `-fail-on-anomaly=true`. Any non-zero anomaly blocks
   release.

## 4. Release-Window Acceptance

These steps require publishing the new image and applying the manifest:

- [ ] Build and push immutable API/Web image tags.
- [ ] Replace mutable `dev-109-*` tags in `deploy/dev-109.yaml`.
- [ ] Apply the manifest and wait for migration initContainers to finish.
- [ ] Confirm two ready API pods and PDB availability.
- [ ] Scrape `/metrics` and confirm database-backed Run gauges are present.
- [ ] Start HITL on pod A, terminate pod A, and Resume through pod B.
- [ ] Run Chat and Builder idempotency while requests are balanced across pods.
- [ ] Trigger the cleanup CronJob manually in dry-run mode first.
- [ ] Run `reconcile-tenancy` after rollout and require `healthy: true`.
- [ ] Roll application image back one revision without reverting additive
  migrations; verify migration status remains clean and new data is readable
  after rolling forward again.

Release commands:

```sh
kubectl --kubeconfig /Users/zhuzi/Downloads/config \
  -n dev-109 apply -f deploy/dev-109.yaml
kubectl --kubeconfig /Users/zhuzi/Downloads/config \
  -n dev-109 rollout status deployment/ontofly-api
kubectl --kubeconfig /Users/zhuzi/Downloads/config \
  -n dev-109 get pods -l app.kubernetes.io/component=api
```

Rollback policy: database migrations are additive and are not rolled down.
Rollback changes only the application image. A dirty migration or reconciliation
anomaly blocks rollout and rollback completion.

## 5. Browser Evidence

- Chat desktop: `.playwright-cli/page-2026-08-21T07-40-17-682Z.png`
- Chat mobile: `.playwright-cli/page-2026-08-21T07-41-48-355Z.png`
- Chat mobile history: `.playwright-cli/page-2026-08-21T07-42-15-040Z.png`
- Builder mobile history: `.playwright-cli/page-2026-08-21T07-47-21-224Z.png`
- Builder mobile conversation: `.playwright-cli/page-2026-08-21T07-47-49-662Z.png`
- Builder desktop: `.playwright-cli/page-2026-08-21T07-48-14-103Z.png`

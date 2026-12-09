# Brief: Terraform provider for Phoenix Alerts

Build a Terraform provider for the Phoenix Alerts Management API
(`https://api.phoenixalerts.com/v1`). The vendor publishes no provider; this one is
ours. Owner: the TidyDaily Platform team; maintainer: @eduardoleal. The repo is public: keep it free of any employer- or customer-specific names, topology or data.

## Goal

Manage a Phoenix Alerts account as code: teams and members, users, on-call
schedules, escalation policies, services and maintenance windows. First consumer is a
trial with one team and about six services, so correctness on those resources matters
more than breadth.

## Ground rules

- **Never run anything that sends a page.** Acceptance tests against the real API page
  real phones. Unit-test every resource against an `httptest` server that replays the
  API shapes below. Gate acceptance tests behind `TF_ACC=1` and never run them yourself;
  leave the command for the owner.
- **No secrets in the repo, logs or state where avoidable.** The provider reads the
  management key from `PHOENIXALERTS_API_KEY` (or a sensitive `api_key` attribute).
  Never print it. Use placeholders such as `pm_EXAMPLE` in docs and tests.
- Do not manage API keys or ingestion keys as resources in v1: the secret would land in
  state.
- Do not invent API fields. The facts below were measured against the live API on
  2026-12-08/09. Anything else: read the vendor docs first
  (`https://help.phoenixincidents.com/en/articles/16777402-phoenix-alerts-management-api`
  and the ten articles it links), and mark unverified fields in code comments.
- Use `terraform-plugin-framework` (not SDKv2) and the current HashiCorp scaffolding
  layout (`terraform-provider-scaffolding-framework`). Check current versions; do not
  guess them.
- Open PRs against `main`; do not push to `main` directly after the first scaffold commit.

## API facts (measured)

- Auth: `Authorization: Bearer <management key>`. Management keys start `pm_`,
  ingestion `pi_`, read-only `pr_`. An ingestion key gets 403 on management routes.
  Revocation takes up to 5 minutes.
- Errors: `{"error":{"type","code","message","request_id","fields"}}`.
- Lists: `{"object":"list","data":[...], ...}`, cursor pagination (`next_cursor`,
  `has_more`). Timestamps carry milliseconds (`2026-12-09T16:03:21.200Z`), which breaks
  naive ISO parsers.
- **Services**: `GET/POST /v1/services`, `POST /v1/services/bulk`. Object:
  `{id, key, name, team:{id,name,key}, description, created_at, updated_at,
  in_maintenance, active_maintenance_window}`. Each service belongs to exactly one team.
  **A service cannot choose an escalation policy**: `escalation_policy_uuid`,
  `escalation_policy_id`, `policy_uuid` and `escalation_policy` are silently ignored on
  create/update. Do not expose such an attribute.
- **Teams and members**: one schedule per team, set with `PUT /v1/teams/{uuid}/schedule`
  (ordered rotation, timezone, rotation start). Overrides exist with reasons
  `VACATION`, `SWAP`, `UNAVAILABLE`, `OTHER`.
- **Escalation policies**: `/v1/escalation-policies` (hyphenated; an underscore path does
  not exist). Policies belong to a team. Selection is by team plus
  `applicable_severities` (array of 1–5, or null for all). Step targets: `USER`,
  `TEAM_NEXT_ON_CALL`, `TEAM_NEXT_ON_CALL_SECONDARY`, `TEAM_FAN_OUT`; cross-team targets
  work. `repeat_count` 0–9. A step targeting a team with no verified contact returns 422
  `UNREACHABLE_TARGET_TEAM`. When updating a step to a `USER` target, send
  `target_team_id: null` explicitly: omitting it merges the stored value and returns 400
  `INVALID_STEP_TARGET`. Unverified: whether `wait_seconds` counts from the previous step
  or from alert creation.
- **Deleting a team** is order-dependent: 409 `TEAM_HAS_MEMBERS`,
  `LINKED_TARGET_LAST_TEAM_MEMBER`, `LAST_DEFAULT_POLICY_REQUIRED`. Working order:
  repoint the last policy step to a `USER` with explicit `target_team_id: null`, remove
  members, then delete. Model resource dependencies so `terraform destroy` follows it, and
  surface these codes as clear diagnostics.
- **Users and contact methods**: types `PHONE` and `EMAIL`. Verification is a start/check
  flow with a 6-digit code sent to the person; Terraform cannot complete it. Manage the
  contact method, expose `verified` as computed, never trigger verify start on apply.
- **Maintenance windows**: `POST /v1/maintenance-windows`
  `{service_uuids:[...], starts_at, ends_at}` → 201
  `{object:"maintenance_window", id, starts_at, ends_at, description, service_uuids,
  created_at, updated_at}`. `ends_at` required and after `starts_at`. `PATCH` extends,
  `DELETE` returns 204. Alerts during a window are recorded with
  `ingestion_outcome: SUPPRESSED` and nobody is paged.

## Suggested scope for v1

Resources: `phoenixalerts_team`, `phoenixalerts_team_member`, `phoenixalerts_user`,
`phoenixalerts_contact_method`, `phoenixalerts_team_schedule`,
`phoenixalerts_escalation_policy`, `phoenixalerts_service`,
`phoenixalerts_maintenance_window`. Data sources: team, user, service. Import support
for every resource. Docs generated with `tfplugindocs`, an `examples/` folder, and a
GitHub Actions workflow for build, `go vet`, unit tests and `golangci-lint` (no
acceptance tests in CI).

Start by reading the vendor's ten Management API articles and writing down the exact
request/response shapes per resource in `docs/api-notes.md`, marking each field
measured / documented / unverified. Then plan, then build resource by resource with
tests. Stop and ask the owner when the docs and the measurements above disagree.

# Phoenix Alerts Management API: notes for the provider

Base URL `https://api.phoenixalerts.com/v1`. Sources:

- **M** (measured): measured against the live API on 2026-12-08/09/10 (see `BRIEF.md`).
- **D** (documented): vendor help articles, read 2026-12-09. Index:
  <https://help.phoenixincidents.com/en/articles/16777402-phoenix-alerts-management-api>.
- **U** (unverified): inferred by us; neither measured nor documented. Each one is
  marked in the code too.

Owner decisions on doc/measurement conflicts (2026-12-09) are listed at the end.

## Common

| Fact | Source |
|---|---|
| `Authorization: Bearer <key>`. Prefixes `pm_` management, `pi_` ingestion, `pr_` read-only | M, D |
| Ingestion key on a management route: 403 | M, D |
| Key revocation takes up to 5 minutes (management and read-only keys) | M, D |
| Error envelope `{"error":{"type","code","message","request_id","fields"}}`; `fields` = `[{path,message}]` on 400/422 only; `x-request-id` header | M, D |
| List envelope `{"object":"list","data":[...],"next_cursor","has_more"}`, `?cursor=` | M (D for alerts only) |
| Page size parameter: `limit` (D on `/v1/on-call/preview` only); the provider does not send it | D |
| Timestamps carry milliseconds, e.g. `2026-12-09T16:03:21.200Z` | M, D |
| Services, teams, maintenance windows and users list endpoints paginate the same way | U |

## Teams: `/v1/teams`

| Call | Body / response | Source |
|---|---|---|
| `POST /v1/teams` | `name` (1–256, required), `key` (slug, optional, generated from name). 201, or **200 if a team with that key exists** | D |
| **`POST /v1/teams` also creates a default escalation policy** named `<Team name> Default`: `is_default: true`, `applicable_severities: null`, created in the same second as the team. Visible in `GET /v1/teams/{uuid}?expand=escalation_policies`. Whether it has steps was not captured | **M (2026-12-10)** |
| Team object | `object:"team"`, `id`, `name`, `key`, `created_at`, `updated_at` | D |
| `GET /v1/teams` | `?name=` substring filter; items add `member_count`, `policy_count`, `service_count` | D |
| `GET /v1/teams/{uuid}` | team plus member list; `?expand=services,escalation_policies` | D |
| Member entry shape in `GET /v1/teams/{uuid}` | `members[]` with `user` or `user_id`, `role`, `in_rotation` | **U** |
| `PATCH /v1/teams/{uuid}` | `name`, `key` | D |
| `DELETE /v1/teams/{uuid}` | 409 `TEAM_HAS_MEMBERS` (M, D), `LINKED_TARGET_LAST_TEAM_MEMBER` (M), `LAST_DEFAULT_POLICY_REQUIRED` (M) | M, D |
| Team delete also removes the team's policies | **U** (implied by the measured working order) | U |

Working delete order (M): repoint the last policy step to a `USER` target with explicit
`target_team_id: null`, remove members, delete the team.

## Team members: `/v1/teams/{uuid}/members`

| Call | Body / response | Source |
|---|---|---|
| `POST .../members` | `user_id` (required), `role` `MEMBER`/`TEAM_ADMIN` (default `MEMBER`). 409 if already a member. Response shape not documented | D |
| `PATCH .../members/{user_uuid}` | `role` and/or `in_rotation` (at least one) | D |
| `DELETE .../members/{user_uuid}` | 409 if a policy step would be left with nobody reachable (`LINKED_TARGET_LAST_TEAM_MEMBER`, M) | M, D |

## Team schedule: `/v1/teams/{uuid}/schedule`

| Call | Body / response | Source |
|---|---|---|
| One schedule per team, set with `PUT` | | M, D |
| `PUT .../schedule` | `timezone` (IANA, required), `rotation_start_at` (ISO-8601, required), `members` (ordered user UUIDs, required; `[]` clears). Replaces the whole schedule | D |
| `GET .../schedule` | `object:"team_schedule"`, `id`, `team{id,name,key}`, `timezone`, `rotation_start_at`, `members[]`, `rotation{name}`, `current_on_call`, `next_handoff_at`, `created_at`, `updated_at` | D |
| Shape of `members[]` in the GET response | user UUID strings or objects with `id` | **U** |
| Overrides `POST/GET/DELETE .../schedule/overrides`, reasons `VACATION`, `SWAP`, `UNAVAILABLE`, `OTHER` | not in v1 scope | M, D |

## Users: `/v1/users`

Measured 2026-12-11 on one throwaway user (create, read, patch each field, delete, recreate, delete).

| Call | Body / response | Source |
|---|---|---|
| `POST /v1/users` | `jira_account_id` (1–256, req), `display_name` (1–256, req), `email` (req, seeded as first contact method), `role` `OWNER`/`MEMBER`, `timezone` (IANA or null). 201; 200 + `reactivated:true` for an inactive user; 409 if active | D |
| `POST /v1/users`, live | `jira_account_id` is not checked against Jira. New user: 201, plus an `EMAIL` contact method with `verification_status: UNVERIFIED`. Inactive user with the same `jira_account_id`: **201** (not 200), same `id`, status back to `ACTIVE`, no `reactivated` field; a field left out of the body (`timezone`) keeps its old value. 409 if active: not measured | **M (docs differ)** |
| User object | `object:"user"`, `id`, `jira_account_id`, `display_name`, `email`, `timezone`, `role`, `status`, `created_at`, `updated_at`, `teams[]`, `reactivated` | D |
| `GET /v1/users` | `?jira_account_id=`, `?status=ACTIVE|INACTIVE|ALL` (default ACTIVE), `?expand=contact_methods,teams` | D |
| `contact_methods` on users in `GET /v1/users` | documented as an array; **measured wrong** (2026-12-09): live returns a per-type summary `{"email":{"status":<string>},"phone":{"status":<string>}}` with no id, address or number. Status values not captured; treat as opaque. The provider ignores it on user lookups | **M (docs wrong)** |
| `contact_methods` with `?expand=contact_methods` | documented as an array of contact method objects; not measured. The contact method resource read needs this and fails with a clear error if it is not an array | **U** |
| `GET /v1/users/{uuid}` | 200, user object with `contact_methods` as a full array (unlike the list). Still 200 for an inactive user | M |
| `PATCH /v1/users/{uuid}` | 200, returns the user. `display_name`, `role`, `timezone` (null clears it) update. `jira_account_id` is accepted with 200 and **ignored**. `email` was sent unchanged only; a change is not measured, so the provider rejects an email-only change at plan time | M |
| `DELETE /v1/users/{uuid}` | 200, returns the user with `status: INACTIVE`: a soft delete. DELETE of a user who is a team member: not measured | M |
| Replacing a user (new `jira_account_id`, optionally with a new `email`) | deactivate, then POST. Whether POST reactivates an inactive user matched by email, or conflicts with it, is not measured | U |

## Contact methods: `/v1/users/{uuid}/contact-methods`

| Call | Body / response | Source |
|---|---|---|
| Types `PHONE`, `EMAIL` | | M, D |
| `POST` | `method_type` (req), `value` (E.164 or email, req), `label` (nullable), `is_primary` (bool), `is_enabled` (bool, default true) | D |
| Object | `object:"contact_method"`, `id`, `method_type`, `value`, `label`, `is_primary`, `verification_status` (`UNVERIFIED`/`VERIFIED`), `is_enabled`, `created_at`, `updated_at` | D |
| `PATCH .../{contact_uuid}` | `value`, `label`, `is_primary`, `is_enabled`; changing `value` resets verification | D |
| `DELETE .../{contact_uuid}` | 409 if it leaves an on-call person unreachable | D |
| Read one contact method | no single GET documented; read via `GET /v1/users?expand=contact_methods&status=ALL` | U |
| `.../verify/start`, `.../verify/check` | 6-digit code to the person. **The provider never calls these** | M, D |

## Escalation policies: `/v1/escalation-policies`

| Call | Body / response | Source |
|---|---|---|
| Hyphenated path; underscore path does not exist | | M |
| `POST` | `policy_name` (1–255, req), `team_uuid` (req), `is_default`, `applicable_severities` (1–5 array or null = all), `repeat_count` (0–9), `auto_resolve_after_hours` (1–720 or null), `steps[]` (req, ≥1, created atomically) | M (target rules), D |
| Policy object | `object:"escalation_policy"`, `id`, `name`, `team{id,name,key}`, `is_default`, `applicable_severities`, `repeat_count`, `auto_resolve_after_hours`, `created_at`, `updated_at`; `GET /{uuid}` adds ordered `steps[]` | D |
| `PATCH /{uuid}` | `policy_name`, `is_default`, `applicable_severities`, `repeat_count`, `auto_resolve_after_hours` | D |
| Move a policy to another team | not documented; provider forces replacement | U |
| `POST` with `is_default: true` for a team that already has a default policy | 409 `CONCURRENT_DEFAULT_CHANGE` ("The team's default escalation policy changed concurrently with this request. Retry."). **Not a race**: it fails every time, with no other writes in flight, so the name is misleading and retrying does not help. Every team has the auto-created default policy (see Teams) | **M (2026-12-10)** |
| Adopting the auto-created default policy | PATCH it (`policy_name`, `repeat_count`, other fields) and replace its steps with the step calls below. Works: measured through an `import` block and the provider's update path, which renamed it, set `repeat_count` and replaced its steps. The provider's create does the same for `is_default = true` | **M (2026-12-10)** |
| `DELETE /{uuid}` | 409 `LAST_DEFAULT_POLICY_REQUIRED` for the team's last default policy. This includes an adopted auto-created policy: it goes with its team, or the provider forgets it first | M, D |
| Step `POST /{uuid}/steps` | `step_order` (unique positive), `wait_seconds` (0 or ≥60), `target_type`, `target_user_id`, `target_team_id` | D |
| Step object | `object:"escalation_step"`, `id`, `step_order`, `wait_seconds`, `target_type`, `user{id,display_name,jira_account_id}` or null, `team` or null | D |
| Step `PATCH /{uuid}/steps/{step_uuid}` | `wait_seconds`, `target_type`, `target_user_id`, `target_team_id`; `step_order` immutable | D |
| Step `DELETE /{uuid}/steps/{step_uuid}` | | D |
| Targets `USER`, `TEAM_NEXT_ON_CALL`, `TEAM_NEXT_ON_CALL_SECONDARY`, `TEAM_FAN_OUT`; cross-team targets work | | M, D |
| 422 `UNREACHABLE_TARGET_TEAM` for a team with no verified contact | | M |
| **On step update to `USER`, send `target_team_id: null` explicitly**; omitting it merges the stored value and returns 400 `INVALID_STEP_TARGET` (docs say "omit or send null") | | M overrides D |
| Whether `wait_seconds` counts from the previous step or from alert creation | | U |
| Selection: team + `applicable_severities`; `is_default` catches the rest | | M, D |

## Services: `/v1/services`

| Call | Body / response | Source |
|---|---|---|
| `POST` | `name` (1–256, req), `key` (slug, optional), `team_uuid` or `team_key` (one req), `description` (≤1024, nullable). Team needs a policy with ≥1 step first | D |
| Object | `id`, `key`, `name`, `team{id,name,key}`, `description`, `created_at`, `updated_at`, `in_maintenance`, `active_maintenance_window` | M |
| `GET /v1/services`, `?team_uuid=`; `GET /v1/services/{uuid}` | | M, D |
| `PATCH /{uuid}` | `name`, `key`, `team_uuid`/`team_key` (reassign), `description` | D |
| `DELETE /{uuid}` | 204; 409 if the service has open alerts | D |
| `POST /v1/services/bulk` | up to 100, 207 per-item status; not used | M, D |
| **No escalation policy on a service**: `escalation_policy_uuid`, `escalation_policy_id`, `policy_uuid`, `escalation_policy` are silently ignored (docs say a policy can be "attached") | | M overrides D |

## Maintenance windows: `/v1/maintenance-windows`

| Call | Body / response | Source |
|---|---|---|
| `POST` | `service_uuids[]` (≥1, req), `starts_at`, `ends_at` (req, after `starts_at`), `description` (≤1000, nullable). 201 | M, D |
| Object | `object:"maintenance_window"`, `id`, `starts_at`, `ends_at`, `description`, `service_uuids`, `created_at`, `updated_at` | M, D |
| `GET /{uuid}`, `GET` list (`?active=true`, `?service_uuid=`), `GET /active` | | D |
| `PATCH /{uuid}` `ends_at` (extend) | | M |
| `PATCH /{uuid}` `service_uuids` (replaces set), `starts_at`, `description` | | D only |
| `DELETE /{uuid}` | 204, cancels immediately | M, D |
| Alerts in a window: `ingestion_outcome: SUPPRESSED`, nobody paged | | M |
| Caller must be admin of every covered service's team, or account owner | | D |

## Not managed in v1

API keys and ingestion keys (`/v1/tenants/me/api-keys`): the raw key would land in state.
Alerts, schedule overrides, bulk endpoints.

## Owner decisions (2026-12-09)

1. Service exposes no escalation policy attribute, settable or computed.
2. Maintenance window: `service_uuids`, `starts_at`, `ends_at`, `description` update in
   place with `PATCH`; only `ends_at` is measured.
3. Team destroy: no automatic step repointing. A 409 on delete becomes a diagnostic
   that lists the manual steps.
4. `phoenixalerts_user` resource ships after the owner measured user update and delete
   (2026-12-11). Destroy deactivates; an inactive user reads as deleted.
5. Escalation policy create with `is_default = true` adopts the team's existing default
   policy (2026-12-10): `GET /v1/teams/{uuid}?expand=escalation_policies`, take the entry with
   `is_default`, PATCH it and reconcile its steps as an update does, and emit a warning. With no
   default policy it POSTs as before. Destroy keeps today's behaviour: the 409
   `LAST_DEFAULT_POLICY_REQUIRED` diagnostic with the manual order. The `escalation_policies`
   array's item fields (`id`, `name`, `is_default`) are read from the same objects as
   `GET /{uuid}`; the expanded shape itself is **U** beyond those three fields.

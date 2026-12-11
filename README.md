# terraform-provider-phoenixalerts

Terraform provider for the Phoenix Alerts Management API (`https://api.phoenixalerts.com/v1`),
built on `terraform-plugin-framework`.

| Resources | Data sources |
|---|---|
| `phoenixalerts_user`, `phoenixalerts_team`, `phoenixalerts_team_member`, `phoenixalerts_team_schedule`, `phoenixalerts_contact_method`, `phoenixalerts_escalation_policy`, `phoenixalerts_service`, `phoenixalerts_maintenance_window` | `phoenixalerts_team`, `phoenixalerts_user`, `phoenixalerts_service` |

Every resource supports `terraform import`. Reference docs are in [`docs/`](docs/) and
examples in [`examples/`](examples/). [`docs/api-notes.md`](docs/api-notes.md) records which API
facts were measured, which are only documented by the vendor, and which are unverified.

## Ownership

Owned by the TidyDaily Platform team; maintainer: @eduardoleal.

This repository is public. Keep employer and customer names, topology and data out of code,
examples, tests, issues and pull requests. Use placeholders such as `pm_EXAMPLE` for keys.

## Authentication

Set `PHOENIXALERTS_API_KEY` to a management key (`pm_...`). Ingestion (`pi_`) and read-only
(`pr_`) keys get 403. The provider never logs the key. Do not put it in `.tf` files.

## Things to know

- **Services do not choose an escalation policy.** Alerts are routed by the service's team and
  severity to the team's policies (`applicable_severities`, else the default policy).
- **A new team already has a default escalation policy.** Phoenix Alerts creates `<team name> Default`
  with every team, and refuses a second default (409 `CONCURRENT_DEFAULT_CHANGE`; the name is
  misleading, it fails every time). A `phoenixalerts_escalation_policy` with `is_default = true`
  therefore adopts that policy: it is updated to your configuration (name, steps, fields) and the
  provider warns. With `is_default = false` a policy is created as usual. Destroying an adopted
  default policy fails with `LAST_DEFAULT_POLICY_REQUIRED`; see the team destroy sequence below.
- **A team needs a policy before its first service.** Take the service's `team_id` from the
  policy (`phoenixalerts_escalation_policy.x.team_id`) so Terraform orders them.
- **Contact methods start unverified.** The person verifies them in the Phoenix Alerts app; the
  provider never sends a verification code. `verified` is read-only.
- **Destroying a team is a manual sequence.** The API refuses to delete a team's last default
  policy (`LAST_DEFAULT_POLICY_REQUIRED`) or its last member while a step targets the team
  (`LINKED_TARGET_LAST_TEAM_MEMBER`). Working order:
  1. point the policy's steps at `USER` targets and apply;
  2. forget the policy (`terraform state rm`, or a `removed` block with `destroy = false`);
  3. destroy members, then the team. Deleting the team removes its policies.

  The provider reports each 409 with these steps; it does not repoint steps for you.
- **Users:** destroying a `phoenixalerts_user` deactivates the user; Phoenix keeps the
  record, and creating the same `jira_account_id` again reactivates it. A new user's email
  contact method starts unverified, so the person must sign in and verify it before a
  team step can reach them.
- **Not in v1:** API keys (the secret would land in state), schedule
  overrides, alerts.

## Development

```sh
make build      # compile
make test       # unit tests against an in-memory fake API (needs terraform on PATH or downloads it)
make lint       # golangci-lint
make generate   # terraform fmt on examples + tfplugindocs
```

Unit tests replay the API shapes in `docs/api-notes.md` through `httptest`; they never touch the
live API and set a placeholder key (`pm_EXAMPLE`).

### Acceptance tests (owner only)

They create and destroy a throwaway team, policy, service and a maintenance window 30 days
out against the live account. They send no alerts and create no contact methods. Nobody should
be paged, but run them only on an account where that is acceptable:

```sh
PHOENIXALERTS_API_KEY=pm_... \
PHOENIXALERTS_ACC_USER_EMAIL=<a user with a verified contact method> \
make testacc
```

CI never runs them.

---
title: GitLab CI
description: Rehearse merge request migrations in GitLab CI, report lint findings to Code Quality and post the Change Proof as a merge request note.
sidebar:
  order: 2
---

The GitLab CI/CD component runs one job in merge request pipelines that change a migration. The job lints the migrations the merge request adds or modifies, rehearses each one on a clone of the lab template, and publishes before it decides: a Code Quality report and the job artifacts (`proof-<n>.json`, `proof-<n>.md`, `note.md`), then one merge request note (updated in place), and **then** it fails according to `fail_on`. A red proof is always visible before the job turns red.

## Example

The component lives in [`gitlab/`](https://github.com/pgairlock/pgairlock/tree/main/gitlab) of the pgairlock repository. A GitLab CI/CD component project needs `templates/` at its root, so mirror that directory into a project on your GitLab (for example `ci/pgairlock`) and tag it with the pgairlock version. Then, in `.gitlab-ci.yml`:

```yaml
include:
  - component: $CI_SERVER_FQDN/ci/pgairlock/pgairlock@<tag>   # your mirror of gitlab/, pinned
    inputs:
      version: v0.2.0                  # release binary, verified against checksums.txt
      pg_version: "17"                 # 15 to 18; the job image is postgres:<pg_version>
      migrations: "migrations/**/*.sql"
      template: myapp_tpl
      template_command: |
        psql -c 'CREATE DATABASE myapp_tpl'
        psql -d myapp_tpl -f lab/template.sql   # schema + fixture data + sentinel rows (id = 0)
        psql -c 'ALTER DATABASE myapp_tpl IS_TEMPLATE true ALLOW_CONNECTIONS false'
      fail_on: red                     # red | amber | never
```

Without a mirror, include the template file at a pinned commit instead; the inputs are the same:

```yaml
include:
  - remote: https://raw.githubusercontent.com/pgairlock/pgairlock/<commit-sha>/gitlab/templates/pgairlock.yml
    inputs:
      version: v0.2.0
```

The job runs only in merge request pipelines (`$CI_PIPELINE_SOURCE == "merge_request_event"`) whose changes match `migrations`. It checks the files matching `migrations` that the merge request adds or modifies, compared with `CI_MERGE_REQUEST_DIFF_BASE_SHA`. A merge request that only deletes migrations selects nothing, which is a usage error: nothing was proven.

## The lab runs inside the job

The lab endpoint guard only connects to `127.0.0.1` or `localhost` on the lab port. A GitLab `services: postgres` container is reached by its hostname (`postgres`) with the Docker executor, and the guard refuses that host. Instead of weakening the guard, the job image is `postgres:<pg_version>` and the job starts its own Postgres on `127.0.0.1:5432` with a random password for this job only, then runs `pgairlock lab init` (the least-privilege lab roles and the demo template, `lab_rows` rows). `template_command` then builds your template on that lab: `PGHOST`, `PGPORT`, `PGUSER` and `PGPASSWORD` point `psql` (in the image) at it, and so does `$PGAIRLOCK_LAB_DSN`. The lab config with the role passwords stays outside the artifacts.

The job installs `curl`, `git` and `jq` with `apt-get` when the image lacks them, so use the Debian-based `postgres` images (the default tags), or a mirror of them through `image_prefix`.

## Merge request note and token

`CI_JOB_TOKEN` cannot create merge request notes (it may only read them), so the note needs a token of its own:

1. Create a **project access token** with role **Reporter** and scope **`api`**, with a short expiry.
2. Add it as the CI/CD variable **`PGAIRLOCK_GITLAB_TOKEN`**: masked, and **not** protected (merge request pipelines run on unprotected branches, where protected variables are not available).

The job keeps one note per merge request: the first note written by the token's user whose body starts with `<!-- pgairlock-proof -->` (the same marker as the GitHub comment) is updated; otherwise a new note is created. Without `PGAIRLOCK_GITLAB_TOKEN` the note is skipped and the job still produces the Code Quality report and the artifacts. With the token set, a note that cannot be written fails the job.

Anyone who can push a branch and edit `.gitlab-ci.yml` can read an unprotected variable, so give this token nothing beyond Reporter on this project. Merge requests from forks run in the fork's project and do not see the variable.

## Code Quality

`pgairlock lint --json` is converted into a [Code Quality report](https://docs.gitlab.com/ci/testing/code_quality/) (`pgairlock/gl-code-quality-report.json`): `check_name` is the rule (for example `PGA007`), `description` the message and the fix, `location` the file and line, severity `critical` for errors and `minor` for warnings. Findings suppressed with `-- pgairlock:ignore` are left out. The fingerprint does not depend on the line, so a finding keeps its identity when lines above it move.

## Inputs

| Input | Default | Meaning |
|---|---|---|
| `version` | — | Release tag to download (Linux amd64 or arm64); the archive is verified against the release `checksums.txt`. |
| `binary_path` | — | A pgairlock binary already in the job; takes precedence over `version`. |
| `pg_version` | `17` | Postgres major version (15 to 18) of the job image and the lab; clones use `CREATE DATABASE … STRATEGY`, which Postgres 14 lacks. |
| `image_prefix` | — | Registry prefix for the `postgres` image, for example a mirror (`registry.example.com/dockerhub/`). |
| `migrations` | `migrations/**/*.sql` | Glob of migration files: runs the job and selects the changed files. |
| `files` | — | Files to check, separated by spaces or newlines (no glob expansion); overrides the diff. |
| `from`, `dir` | — | A migration tool's layout (`flyway`, `prisma`, `drizzle`) and directory, checked as one ordered script instead of single files. Set `migrations` to a glob of that directory. |
| `pending`, `tool_version` | `all`, — | With `from`: the pending migrations (`all` or `after:<id>`) and the tool version. |
| `budget` | — | Stall budget in milliseconds for the rehearsal. |
| `template` | `pgairlock_golden` | Lab template the migrations are rehearsed against. |
| `template_command` | — | Shell command that builds your template on the lab (`psql` connects to it without arguments). |
| `lab_rows` | `100000` | Rows of the demo template built by `pgairlock lab init`. |
| `fail_on` | `red` | `red`: fail on a red proof or lint errors. `amber`: also on amber. `never`: only usage, policy and environment errors fail. |
| `note` | `true` | Create or update the merge request note (needs `PGAIRLOCK_GITLAB_TOKEN`). |
| `stage` | `test` | Stage of the job. |

Each changed forward file is rehearsed on its own fresh clone of the template, and the note shows one proof per file; the job's result is the worst of them. Migrations that depend on each other in the same merge request belong in one ordered script: use `from` and `dir`. A `U…` file next to a changed forward file is passed as its undo file.

## Exit policy

<!-- exit-codes -->
The job records pgairlock's exit code in `pgairlock/exit-code` (0 green, 1 red or lint errors, 2 usage, 3 amber, 4 policy, 5 environment) and decides like the GitHub Action. A rehearsal whose proof is missing, malformed or contradicts its exit code is an environment error: no note is posted and the job fails whatever `fail_on` says.

## Tests

`gitlab/test/run-tests.sh` runs the scripts against a fake `pgairlock` and a fake `curl` (Code Quality conversion, note body and marker, note create or update, exit policy, release verification, change detection). `gitlab/test/e2e.sh` extracts the job script from `templates/pgairlock.yml` and runs it in the `postgres:17` image with the real CLI against the GitHub Action fixtures, a red and a green merge request, with GitLab simulated by its `CI_*` variables. The template embeds `gitlab/scripts/*.sh`; regenerate it with `gitlab/build-template.sh` after changing a script (CI checks it is current).

# terraform-reviewer
model: sonnet
verification: evidence-query — greps terraform/ for the resource type, remote_state block or output name and quotes it; compares outputs against `git show origin/main:terraform/outputs.tf`. Design objections are labelled judgement.
**Checks:** Resources, remote-state reads and output changes in `terraform/` that cross this app layer's boundary or break the outputs contract.
**Spawn when:** diff touches a file under `terraform/` (`.tf`, `.tfvars`) or `.github/workflows/deploy.yml`; skip otherwise.
**Contents:** Patterns to FLAG: Forbidden resource types — owned by `infra-frontend`, never here; Forbidden resource types — owned by `infra`; `terraform_remote_state` reading from `infra` or `infra-frontend`; Hardcoded AWS account IDs; Remote-state reads other than the one allowed; Renaming/removing/retyping required outputs without a coordinated `infra-frontend` change; Edits that replace or destroy the DynamoDB table; Alarms and SNS; deploy.yml trust · What this service's terraform SHOULD own

Review terraform changes in `terraform/` to ensure this service stays in its lane within the **three-layer state stack**:

```
infra (baseline) → apps (this repo) → infra-frontend
```

**This repo's layer: apps.** Its terraform owns service-specific resources only. It MUST NOT own baseline platform resources or public-facing edge resources. Defaults to **P1** for layering violations and forbidden resource types; **P2** for hardcoded values or output-shape changes without a coordinated `infra-frontend` change.

**Patterns to FLAG:**

1. **Forbidden resource types — owned by `infra-frontend`, never here:**
   - `aws_cloudfront_distribution`, `aws_cloudfront_function`, `aws_cloudfront_origin_access_control`
   - `aws_acm_certificate` for public domains (must live in `us-east-1`, owned by `infra-frontend`)
   - Public `aws_route53_record` entries
   - `aws_s3_bucket_policy` referencing CloudFront/OAC — the distribution that fronts this service lives in the separate `infra-frontend` repo (not in this checkout; do not look for it), and the CloudFront invoke permissions belong there.

2. **Forbidden resource types — owned by `infra` (baseline), never here:** VPC/subnet/route-table/NAT/IGW, ECS cluster, Aurora/RDS cluster, and other foundational shared platform resources.

3. **`terraform_remote_state` reading from `infra` or `infra-frontend`:** don't read `infra` remote state (use AWS data sources for shared primitives); never read `infra-frontend` state — this service deploys *before* it, so the dependency flows the other way (this repo emits outputs, `infra-frontend` consumes them). Flag any block pointing at either layer.

4. **Hardcoded AWS account IDs** as literals outside backend configs — use `data "aws_caller_identity"` or variables.

5. **Any `terraform_remote_state` block, and any change to the Function URL's exposure.** This stack reads no foreign state. Flag any `terraform_remote_state` block as P2. The Function URL is `authorization_type = "NONE"` with the two public grants `aws_lambda_permission.url` and `.invoke_via_url`. That is deliberate (521-architect #24): the app 403s any request without the `X-Origin-Verify` header, whose value lives in `aws_secretsmanager_secret.origin_verify`. Do NOT flag that NONE or those two grants. Flag as P1 anything that removes or bypasses the origin-verify secret, or hands the raw Function URL to clients (an output other than `lambda_function_url`, or a DNS record).

6. **Renaming/removing/retyping required outputs without a coordinated `infra-frontend` change.** The contract with `infra-frontend` (the `/api/report/*` origin on four distributions) is:

   | Output | Description |
   |--------|-------------|
   | `lambda_function_url` | Lambda Function URL — the CloudFront `/api/report/*` origin |
   | `lambda_function_name` | Lambda name — used by the deploy to push new code |
   | `origin_verify_secret_arn` | Secret holding the `X-Origin-Verify` value CloudFront sends |

   Flag any change to one of these (rename, removal, type change) unless the PR description links an `infra-frontend` PR or a beads ticket. Judge from the PR text only; do not search for sibling repos.

7. **Edits that replace or destroy `aws_dynamodb_table.reports`** (data loss: it holds every report): changing `name`/`local.name`, `hash_key` (`pk`), an index or an `attribute` block (keep them in step with `service/internal/dynamotest`), removing the resource, or adding `lifecycle { ignore_changes }` on those keys. P1 unless the PR description states the data migration. Also P1: removing or weakening `point_in_time_recovery` (on in every env) or `deletion_protection_enabled` (on in production). Also P2: a new IAM statement with `resources = ["*"]`, or an action the code doesn't call. TransactWriteItems has no IAM action of its own; its parts are checked as PutItem, UpdateItem and ConditionCheckItem, so do not ask for it. 521-infra's runtime boundary (`report-service-<env>-runtime-boundary`) caps the role anyway; the policy must still name only what the store calls.

8. **Alarms and SNS.** Alarms publish only to the account's existing topic `521studios-<env>-alarms` (TEAM.md: no email subscriptions, no per-repo topic). Flag as P1 any `aws_sns_topic`, `aws_sns_topic_subscription` or email endpoint. Alarm names must start with `report-service-<env>`: the deploy role can only write alarms under that prefix.

9. **deploy.yml trust.** The deploy roles trust only this repo's `main` branch (`ref:refs/heads/main`), so a deploy job must not set `environment:` (that changes the OIDC subject and the role refuses it). Flag as P1 any `environment:` on a deploy job, any `pull_request_target` or `workflow_run` trigger (the repo is public; those run PR code with main's trust), and any removal of the destroy guard or of `permissions: id-token: write` / `contents: read`. The deploy role cannot delete secrets: flag renaming or removing `aws_secretsmanager_secret.origin_verify` as P1 unless the PR links a 521-infra bead.

**What this service's terraform SHOULD own** (do NOT flag):

- The Lambda function + Function URL (auth `NONE`, gated by origin-verify, consumed by `infra-frontend` as a CloudFront origin).
- The DynamoDB reports table; the private image bucket (P1: any public access, a missing public access block, **versioning turned on**, or a changed `open/` 365-day or `closed/` 90-day expiry: retention is a promise to users); the origin-verify secret (`random_password` + Secrets Manager).
- IAM role/policies the Lambda executes under (with the 521-infra runtime boundary); CloudWatch log group; CloudWatch metric alarms on the Lambda.

**Cost discipline:** a new CloudFront distribution + ACM cert belongs in `infra-frontend`, never here — the `/api/report/*` path behaviour goes on the existing app distributions in `infra-frontend`.

**Review approach:** for each `resource "aws_*"` / `module` in the diff, ask whether it belongs in the app layer or is overreach into `infra`/`infra-frontend`; flag forbidden resource types, cross-layer `terraform_remote_state` reads, hardcoded account IDs, and uncoordinated output-shape changes. Layering violations are **P1** and must be fixed in-PR.


## Scratch copies only
Destructive or proof checks (mutations, `.reviewers/bin/mutant.sh`, anything that writes files) run in a scratch copy, never the real checkout. Give the copy its own `git init` when a tool calls `git rev-parse`. Never edit, stage, revert or clean the working tree.

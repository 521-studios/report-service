terraform {
  required_version = ">= 1.6"
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.6"
    }
  }
  backend "s3" {
    # bucket + key are passed via -backend-config at init (see deploy.yml)
    region = "us-east-2"
  }
}

provider "aws" {
  region = var.aws_region
}

data "aws_caller_identity" "current" {}

locals {
  name = "report-service-${var.env}"
  tags = {
    Project     = "report-service"
    Environment = var.env
    Service     = local.name
    ManagedBy   = "terraform"
  }
  # The account's one alarm topic, 521-infra's. Who hears it is set there.
  alarm_topic_arn = "arn:aws:sns:${var.aws_region}:${data.aws_caller_identity.current.account_id}:521studios-${var.env}-alarms"
}

# ─── DynamoDB: one table ─────────────────────────────────────────────────────
# REPORT#<id>, LIMIT#<day>[#<sub>], BLOCK#<sub> (internal/store). Keep the
# shape in step with service/internal/dynamotest.
resource "aws_dynamodb_table" "reports" {
  name                        = local.name
  billing_mode                = "PAY_PER_REQUEST"
  hash_key                    = "pk"
  deletion_protection_enabled = var.env == "production"

  dynamic "attribute" {
    for_each = ["pk", "id", "sub", "status"]
    content {
      name = attribute.value
      type = "S"
    }
  }

  global_secondary_index {
    name               = "by_status"
    hash_key           = "status"
    range_key          = "id"
    projection_type    = "INCLUDE"
    non_key_attributes = ["sub", "app", "kind", "title", "reply", "unread", "created_at"]
  }

  global_secondary_index {
    name               = "by_sub"
    hash_key           = "sub"
    range_key          = "id"
    projection_type    = "INCLUDE"
    non_key_attributes = ["status", "app", "kind", "title", "reply", "unread", "created_at"]
  }

  ttl {
    attribute_name = "ttl"
    enabled        = true
  }

  point_in_time_recovery {
    enabled = true
  }

  tags = local.tags
}

# ─── S3: the pictures ────────────────────────────────────────────────────────
# Private, and never versioned: with versions on, a delete keeps the old copy,
# which would break the retention users are promised.
resource "aws_s3_bucket" "images" {
  bucket = "521studios-${var.env}-report-images"
  tags   = local.tags
}

resource "aws_s3_bucket_public_access_block" "images" {
  bucket                  = aws_s3_bucket.images.id
  block_public_acls       = true
  block_public_policy     = true
  ignore_public_acls      = true
  restrict_public_buckets = true
}

# The browser uploads straight here with a presigned POST. The admin page reads
# a picture (its link is signed too) to check its hash before showing it.
resource "aws_s3_bucket_cors_configuration" "images" {
  bucket = aws_s3_bucket.images.id
  cors_rule {
    allowed_methods = ["GET", "POST"]
    allowed_origins = var.app_origins
    allowed_headers = ["*"]
    max_age_seconds = 3000
  }
}

# Closing a report copies its picture from open/ to closed/, which restarts
# the clock (internal/images).
resource "aws_s3_bucket_lifecycle_configuration" "images" {
  bucket = aws_s3_bucket.images.id
  dynamic "rule" {
    for_each = { open = 365, closed = 90 }
    content {
      id     = "${rule.key}-${rule.value}-days"
      status = "Enabled"
      filter {
        prefix = "${rule.key}/"
      }
      expiration {
        days = rule.value
      }
    }
  }
}

# ─── Secrets Manager: CloudFront origin-verify header value ──────────────────
# The app distributions send it as X-Origin-Verify on /api/report/*;
# the Lambda 403s requests without it. Staging's value is generated here;
# production's is Devon's to set out of band.
resource "random_password" "origin_verify" {
  count   = var.env == "production" ? 0 : 1
  length  = 48
  special = false
}

resource "aws_secretsmanager_secret" "origin_verify" {
  name = "report-service/${var.env}/origin-verify"
  tags = local.tags
}

resource "aws_secretsmanager_secret_version" "origin_verify" {
  count         = var.env == "production" ? 0 : 1
  secret_id     = aws_secretsmanager_secret.origin_verify.id
  secret_string = random_password.origin_verify[0].result
}

# ─── IAM ─────────────────────────────────────────────────────────────────────
data "aws_iam_policy_document" "lambda_assume" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

# The deploy role may only create this role under 521-infra's runtime boundary.
resource "aws_iam_role" "lambda" {
  name                 = local.name
  assume_role_policy   = data.aws_iam_policy_document.lambda_assume.json
  permissions_boundary = "arn:aws:iam::${data.aws_caller_identity.current.account_id}:policy/${local.name}-runtime-boundary"
  tags                 = local.tags
}

resource "aws_iam_role_policy_attachment" "basic" {
  role       = aws_iam_role.lambda.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

# TransactWriteItems has no IAM action of its own: each part is checked as
# PutItem, UpdateItem or ConditionCheckItem.
data "aws_iam_policy_document" "lambda" {
  statement {
    actions   = ["dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:DeleteItem", "dynamodb:ConditionCheckItem"]
    resources = [aws_dynamodb_table.reports.arn]
  }
  statement {
    actions   = ["dynamodb:Query"]
    resources = ["${aws_dynamodb_table.reports.arn}/index/*"]
  }
  # PutObject also signs the upload form.
  statement {
    actions   = ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"]
    resources = ["${aws_s3_bucket.images.arn}/open/*", "${aws_s3_bucket.images.arn}/closed/*"]
  }
  # Without ListBucket, S3 answers 403, not 404, for a picture that never came.
  statement {
    actions   = ["s3:ListBucket"]
    resources = [aws_s3_bucket.images.arn]
  }
  statement {
    actions   = ["secretsmanager:GetSecretValue"]
    resources = [aws_secretsmanager_secret.origin_verify.arn]
  }
}

resource "aws_iam_role_policy" "lambda" {
  name   = local.name
  role   = aws_iam_role.lambda.id
  policy = data.aws_iam_policy_document.lambda.json
}

# ─── Lambda ──────────────────────────────────────────────────────────────────
resource "aws_cloudwatch_log_group" "api" {
  name              = "/aws/lambda/${local.name}"
  retention_in_days = 60 # longer than backups' 35: a restore needs the REPORTS_DELETED lines (README)
  tags              = local.tags
}

resource "aws_lambda_function" "api" {
  function_name    = local.name
  role             = aws_iam_role.lambda.arn
  filename         = var.lambda_zip_path
  source_code_hash = filebase64sha256(var.lambda_zip_path)
  handler          = "bootstrap"
  runtime          = "provided.al2023"
  architectures    = ["arm64"]
  memory_size      = 256
  timeout          = 15 # key fetch (up to 5 s) + DynamoDB retries

  reserved_concurrent_executions = 20

  environment {
    variables = {
      ENV                     = var.env
      OIDC_ISSUER             = var.oidc_issuer
      USER_AUDIENCES          = join(",", var.user_audiences)
      TABLE                   = aws_dynamodb_table.reports.name
      BUCKET                  = aws_s3_bucket.images.id
      ORIGIN_VERIFY_SECRET_ID = aws_secretsmanager_secret.origin_verify.arn
    }
  }

  depends_on = [aws_cloudwatch_log_group.api, aws_iam_role_policy.lambda]
  tags       = local.tags
}

# Public Function URL behind CloudFront: auth NONE, gated by X-Origin-Verify in
# the app, then by tokens. The raw URL is never handed to clients.
resource "aws_lambda_function_url" "api" {
  function_name      = aws_lambda_function.api.function_name
  authorization_type = "NONE"
}

# An auth-NONE Function URL still needs both public grants in the resource policy.
resource "aws_lambda_permission" "url" {
  statement_id           = "AllowPublicFunctionUrl"
  action                 = "lambda:InvokeFunctionUrl"
  function_name          = aws_lambda_function.api.function_name
  principal              = "*"
  function_url_auth_type = "NONE"
}

resource "aws_lambda_permission" "invoke_via_url" {
  statement_id             = "AllowPublicInvokeViaUrl"
  action                   = "lambda:InvokeFunction"
  function_name            = aws_lambda_function.api.function_name
  principal                = "*"
  invoked_via_function_url = true
}

# ─── Alarms ──────────────────────────────────────────────────────────────────
# Errors: the function crashed or failed to start (a store error is a 500
# answer, not a Lambda error, and shows in the 5xx alarm instead).
resource "aws_cloudwatch_metric_alarm" "errors" {
  alarm_name          = "${local.name}-errors"
  alarm_description   = "report-service crashed or failed to start. Its log, /aws/lambda/${local.name}, has the error."
  namespace           = "AWS/Lambda"
  metric_name         = "Errors"
  dimensions          = { FunctionName = aws_lambda_function.api.function_name }
  statistic           = "Sum"
  period              = 300
  evaluation_periods  = 1
  threshold           = 1
  comparison_operator = "GreaterThanOrEqualToThreshold"
  treat_missing_data  = "notBreaching"
  alarm_actions       = [local.alarm_topic_arn]
  ok_actions          = [local.alarm_topic_arn]
  tags                = local.tags
}

resource "aws_cloudwatch_metric_alarm" "throttled" {
  alarm_name          = "${local.name}-throttled"
  alarm_description   = "Lambda turned requests to report-service away with a 429: more ran at once than its concurrency limit allows, or more came per second than 10 times that (reserved_concurrent_executions)."
  namespace           = "AWS/Lambda"
  metric_name         = "Throttles"
  dimensions          = { FunctionName = aws_lambda_function.api.function_name }
  statistic           = "Sum"
  period              = 300
  evaluation_periods  = 1
  threshold           = 1
  comparison_operator = "GreaterThanOrEqualToThreshold"
  treat_missing_data  = "notBreaching"
  alarm_actions       = [local.alarm_topic_arn]
  ok_actions          = [local.alarm_topic_arn]
  tags                = local.tags
}

# 500s: a store or picture error, or an unreachable issuer.
resource "aws_cloudwatch_metric_alarm" "url_5xx" {
  alarm_name          = "${local.name}-5xx"
  alarm_description   = "report-service answered 5xx at least 5 times in 5 minutes (store, picture or issuer trouble). Search /aws/lambda/${local.name}."
  namespace           = "AWS/Lambda"
  metric_name         = "Url5xxCount"
  dimensions          = { FunctionName = aws_lambda_function.api.function_name }
  statistic           = "Sum"
  period              = 300
  evaluation_periods  = 1
  threshold           = 5
  comparison_operator = "GreaterThanOrEqualToThreshold"
  treat_missing_data  = "notBreaching"
  alarm_actions       = [local.alarm_topic_arn]
  ok_actions          = [local.alarm_topic_arn]
  tags                = local.tags
}

# Everyone's 200 reports for the day are used up: a busy day, or abuse.
resource "aws_cloudwatch_log_metric_filter" "daily_limit" {
  name           = "${local.name}-daily-limit"
  log_group_name = aws_cloudwatch_log_group.api.name
  pattern        = "{ $.event = \"REPORT_DAILY_LIMIT\" }"
  metric_transformation {
    name      = "DailyLimit"
    namespace = "report-service/${var.env}"
    value     = "1"
  }
}

resource "aws_cloudwatch_metric_alarm" "daily_limit" {
  alarm_name          = "${local.name}-daily-limit"
  alarm_description   = "report-service is refusing reports: all 200 for the day (UTC) are used. If one person sent most of them, an admin can block them (README)."
  namespace           = "report-service/${var.env}"
  metric_name         = "DailyLimit"
  statistic           = "Sum"
  period              = 300
  evaluation_periods  = 1
  threshold           = 1
  comparison_operator = "GreaterThanOrEqualToThreshold"
  treat_missing_data  = "notBreaching"
  alarm_actions       = [local.alarm_topic_arn]
  tags                = local.tags
}

# A saved report. No ok_actions: the alarm going back to OK isn't news.
resource "aws_cloudwatch_log_metric_filter" "arrived" {
  name           = "${local.name}-arrived"
  log_group_name = aws_cloudwatch_log_group.api.name
  pattern        = "{ $.event = \"REPORT_ARRIVED\" }"
  metric_transformation {
    name      = "Arrived"
    namespace = "report-service/${var.env}"
    value     = "1"
  }
}

# 15 minutes, so several reports close together raise it once.
resource "aws_cloudwatch_metric_alarm" "arrived" {
  alarm_name          = "${local.name}-arrived"
  alarm_description   = "Not a fault: at least one problem report arrived. An admin can read it at https://encounters.${var.env == "production" ? "" : "${var.env}."}521studios.com/?view=reports"
  namespace           = "report-service/${var.env}"
  metric_name         = "Arrived"
  statistic           = "Sum"
  period              = 900
  evaluation_periods  = 1
  threshold           = 1
  comparison_operator = "GreaterThanOrEqualToThreshold"
  treat_missing_data  = "notBreaching"
  alarm_actions       = [local.alarm_topic_arn]
  tags                = local.tags
}

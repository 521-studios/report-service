variable "env" {
  description = "Deployment environment (staging | production)"
  type        = string
  validation {
    condition     = contains(["staging", "production"], var.env)
    error_message = "env must be staging or production."
  }
}

variable "aws_region" {
  description = "AWS region"
  type        = string
  default     = "us-east-2"
}

variable "lambda_zip_path" {
  description = "Path to the built Lambda bootstrap zip"
  type        = string
  default     = "../function.zip"
}

variable "oidc_issuer" {
  description = "Issuer of user and service tokens (auth-service)"
  type        = string
}

variable "user_audiences" {
  description = "Client ids of the SPAs whose sign-in tokens are accepted"
  type        = list(string)
}

variable "app_origins" {
  description = "Origins whose pages upload pictures (the bucket's CORS rule)"
  type        = list(string)
}

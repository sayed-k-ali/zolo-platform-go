variable "name" { type = string }
variable "cluster_arn" { type = string }
variable "vpc_id" { type = string }
variable "subnet_ids" { type = list(string) }
variable "image" { type = string }
variable "command" { type = list(string) }
variable "desired_count" { type = number }
variable "cpu" {
  type    = number
  default = 256
}
variable "memory" {
  type    = number
  default = 512
}
variable "container_port" {
  type    = number
  default = null
}
variable "target_group_arn" {
  type    = string
  default = null
}
variable "ingress_security_group_ids" {
  type    = list(string)
  default = []
}
variable "environment" {
  type    = map(string)
  default = {}
}
variable "secret_arns" {
  type    = map(string) # env_name => ssm_or_secrets_manager_arn
  default = {}
}
variable "stop_timeout_seconds" {
  type    = number
  default = 30
}
variable "min_healthy_percent" {
  type    = number
  default = 100
}
variable "max_healthy_percent" {
  type    = number
  default = 200
}
variable "log_retention_days" {
  type    = number
  default = 14
}
variable "aws_region" {
  type    = string
  default = "ap-southeast-1"
}
variable "vpc_id" { type = string }
variable "public_subnet_ids" { type = list(string) }
variable "private_subnet_ids" { type = list(string) }
variable "app_image" { type = string }
variable "erp_base_url" { type = string }
variable "drain_grace_period_seconds" {
  type    = number
  default = 15
}

variable "api_port" {
  type    = number
  default = 8080
}
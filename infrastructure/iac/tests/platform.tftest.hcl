mock_provider "aws" {
  mock_resource "aws_lb" {
    defaults = {
      arn = "arn:aws:elasticloadbalancing:ap-southeast-1:123456789012:loadbalancer/app/zolo-sync-alb/1234567890abcdef"
    }
  }

  mock_resource "aws_lb_target_group" {
    defaults = {
      arn = "arn:aws:elasticloadbalancing:ap-southeast-1:123456789012:targetgroup/zolo-sync-api-tg/1234567890abcdef"
    }
  }

  mock_data "aws_iam_policy_document" {
    defaults = {
      json = "{\"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",\"Principal\":{\"Service\":\"ecs-tasks.amazonaws.com\"},\"Action\":\"sts:AssumeRole\"}]}"
    }
  }

  mock_resource "aws_iam_role" {
    defaults = {
      arn = "arn:aws:iam::123456789012:role/mock-role"
    }
  }
}

variables {
  vpc_id                     = "vpc-12345678"
  public_subnet_ids          = ["subnet-pub-1", "subnet-pub-2"]
  private_subnet_ids         = ["subnet-priv-1", "subnet-priv-2"]
  app_image                  = "123456789012.dkr.ecr.ap-southeast-1.amazonaws.com/zolo-sync:test"
  erp_base_url               = "https://erp.example.com"
  drain_grace_period_seconds = 15
  api_port                   = 8080
}

override_resource {
  target = module.api.aws_iam_role.task
  values = { arn = "arn:aws:iam::123456789012:role/zolo-api-task-role" }
}

override_resource {
  target = module.api.aws_iam_role.execution
  values = { arn = "arn:aws:iam::123456789012:role/zolo-api-exec-role" }
}

override_resource {
  target = module.worker.aws_iam_role.task
  values = { arn = "arn:aws:iam::123456789012:role/zolo-worker-task-role" }
}

override_resource {
  target = module.worker.aws_iam_role.execution
  values = { arn = "arn:aws:iam::123456789012:role/zolo-worker-exec-role" }
}

run "verify_security_and_drain_invariants" {
  command = plan

  assert {
    condition     = length(module.worker.security_group_id) > 0 && module.worker.stop_timeout_seconds >= var.drain_grace_period_seconds
    error_message = "Worker stopTimeout must be >= drain_grace_period_seconds so SIGTERM drain can finish."
  }

  assert {
    condition     = length(aws_security_group.alb.ingress) == 1 && aws_lb_target_group.api.health_check[0].path == "/readyz"
    error_message = "ALB target group must use /readyz for traffic draining."
  }

  assert {
    condition     = module.api.task_role_arn != module.worker.task_role_arn
    error_message = "API and worker must have separate task roles."
  }

  assert {
    condition     = module.api.container_port == var.api_port
    error_message = "API container port must be ${var.api_port}"
  }

  assert {
    condition     = aws_db_instance.postgres.engine == "postgres" && aws_db_instance.postgres.multi_az == true
    error_message = "RDS Postgres database must be configured with Multi-AZ for high availability."
  }
}
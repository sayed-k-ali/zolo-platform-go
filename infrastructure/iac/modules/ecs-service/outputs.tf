output "security_group_id" { value = aws_security_group.this.id }
output "task_role_arn" { value = aws_iam_role.task.arn }
output "execution_role_arn" { value = aws_iam_role.execution.arn }
output "task_definition_arn" { value = aws_ecs_task_definition.this.arn }
output "stop_timeout_seconds" { value = var.stop_timeout_seconds }
output "container_port" { value = var.container_port }
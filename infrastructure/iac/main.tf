resource "aws_ecs_cluster" "main" {
  name = "zolo-sync"
}

# Secrets (values populated out-of-band so they never sit in HCL/state)
resource "aws_secretsmanager_secret" "db_pass" {
  name = "zolo-sync/db-pass"
}

resource "aws_secretsmanager_secret" "erp_api_key" {
  name = "zolo-sync/erp-api-key"
}

# ALB in front of the API only
resource "aws_security_group" "alb" {
  name   = "zolo-sync-alb-sg"
  vpc_id = var.vpc_id

  ingress {
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_lb" "api" {
  name               = "zolo-sync-alb"
  load_balancer_type = "application"
  subnets            = var.public_subnet_ids
  security_groups    = [aws_security_group.alb.id]
}

resource "aws_lb_target_group" "api" {
  name        = "zolo-sync-api-tg"
  port        = var.api_port
  protocol    = "HTTP"
  target_type = "ip"
  vpc_id      = var.vpc_id

  health_check {
    path                = "/readyz"
    matcher             = "200"
    interval            = 15
    timeout             = 3
    healthy_threshold   = 2
    unhealthy_threshold = 2
  }
}

resource "aws_lb_listener" "api" {
  load_balancer_arn = aws_lb.api.arn
  port              = 443
  protocol          = "HTTPS"
  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.api.arn
  }
}

module "api" {
  source                     = "./modules/ecs-service"
  name                       = "zolo-api"
  cluster_arn                = aws_ecs_cluster.main.arn
  vpc_id                     = var.vpc_id
  subnet_ids                 = var.private_subnet_ids
  image                      = var.app_image
  command                    = ["--mode", "api"]
  desired_count              = 2
  container_port             = var.api_port
  target_group_arn           = aws_lb_target_group.api.arn
  ingress_security_group_ids = [aws_security_group.alb.id]
  stop_timeout_seconds       = var.drain_grace_period_seconds + 10
  environment = {
    APP_ENV      = "production"
    LOG_LEVEL    = "info"
    SERVER_PORT  = var.api_port
    DB_HOST      = aws_db_instance.postgres.address
    DB_PORT      = aws_db_instance.postgres.port
    DB_USER      = aws_db_instance.postgres.username
    DB_NAME      = aws_db_instance.postgres.db_name
    ERP_BASE_URL = var.erp_base_url
  }
  secret_arns = {
    DB_PASS = aws_secretsmanager_secret.db_pass.arn
  }
}

module "worker" {
  source               = "./modules/ecs-service"
  name                 = "zolo-worker"
  cluster_arn          = aws_ecs_cluster.main.arn
  vpc_id               = var.vpc_id
  subnet_ids           = var.private_subnet_ids
  image                = var.app_image
  command              = ["--mode", "worker"]
  desired_count        = 2
  stop_timeout_seconds = var.drain_grace_period_seconds + 15 # Buffer on top of SIGTERM drain
  environment = {
    APP_ENV      = "production"
    LOG_LEVEL    = "info"
    DB_HOST      = aws_db_instance.postgres.address
    DB_PORT      = aws_db_instance.postgres.port
    DB_USER      = aws_db_instance.postgres.username
    DB_NAME      = aws_db_instance.postgres.db_name
    ERP_BASE_URL = var.erp_base_url
  }
  secret_arns = {
    DB_PASS     = aws_secretsmanager_secret.db_pass.arn
    ERP_API_KEY = aws_secretsmanager_secret.erp_api_key.arn #assume the real case, ERP API must have secret key or any credential
  }
}

# RDS Postgres (only reachable from API and Worker SGs)
resource "aws_security_group" "db" {
  name   = "zolo-sync-db-sg"
  vpc_id = var.vpc_id

  ingress {
    from_port       = 5432
    to_port         = 5432
    protocol        = "tcp"
    security_groups = [module.api.security_group_id, module.worker.security_group_id]
  }
}

resource "aws_db_subnet_group" "main" {
  name       = "zolo-sync-db-subnets"
  subnet_ids = var.private_subnet_ids
}

resource "aws_db_instance" "postgres" {
  identifier                  = "zolo-sync-db"
  engine                      = "postgres"
  engine_version              = "16"
  instance_class              = "db.t4g.micro"
  allocated_storage           = 20
  db_name                     = "zolo"
  username                    = "zolo_app"
  manage_master_user_password = true
  db_subnet_group_name        = aws_db_subnet_group.main.name
  vpc_security_group_ids      = [aws_security_group.db.id]
  skip_final_snapshot         = false
  multi_az                    = true
}
provider "aws" {
  region = var.region

  default_tags {
    tags = merge({ Application = "surfmonkey", ManagedBy = "terraform" }, var.tags)
  }
}

locals {
  package_url = "https://github.com/newfoundcodes/surfmonkey/releases/download/v${var.surfmonkey_version}/surfmonkey_${var.surfmonkey_version}-1_${var.architecture}.deb"
  api_key     = var.api_key != null ? var.api_key : random_password.api_key.result

  # Everything the service reads. The package's own configuration keeps its
  # defaults (the sandbox, the URL policy, the data directories); this opens
  # the listener, sets the key and the size, and logs JSON for journald.
  environment = merge(
    {
      SURFMONKEY_SERVER_HOST                      = "0.0.0.0"
      SURFMONKEY_SERVER_PORT                      = tostring(var.port)
      SURFMONKEY_SECURITY_API_KEYS                = local.api_key
      SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS = tostring(var.slots)
      SURFMONKEY_LOGGING_FORMAT                   = "json"
    },
    var.extra_environment,
  )
}

# Canonical's current Ubuntu 24.04 (Noble) image; the package installs on it
# at first boot. Skipped when ami_id names an image that has Surfmonkey.
data "aws_ami" "ubuntu" {
  count       = var.ami_id == "" ? 1 : 0
  most_recent = true
  owners      = ["099720109477"] # Canonical

  filter {
    name   = "name"
    values = ["ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-${var.architecture}-server-*"]
  }

  filter {
    name   = "virtualization-type"
    values = ["hvm"]
  }
}

resource "random_password" "api_key" {
  length  = 40
  special = false
}

resource "aws_security_group" "surfmonkey" {
  name_prefix = "${var.name}-"
  description = "Surfmonkey API"
  vpc_id      = var.vpc_id

  lifecycle {
    create_before_destroy = true
  }
}

resource "aws_vpc_security_group_ingress_rule" "api" {
  for_each = toset(var.allowed_cidrs)

  security_group_id = aws_security_group.surfmonkey.id
  description       = "Surfmonkey API"
  ip_protocol       = "tcp"
  from_port         = var.port
  to_port           = var.port
  cidr_ipv4         = each.value
}

# The browser fetches pages and the package comes from GitHub: all outbound
# traffic is allowed. Narrow it with urlPolicy and a proxy when the pages are
# not yours (see the hardening guide).
resource "aws_vpc_security_group_egress_rule" "all" {
  security_group_id = aws_security_group.surfmonkey.id
  description       = "Everything out"
  ip_protocol       = "-1"
  cidr_ipv4         = "0.0.0.0/0"
}

# Session Manager gives a shell (and port forwarding) without an SSH key or an
# open port 22.
resource "aws_iam_role" "instance" {
  count = var.enable_ssm ? 1 : 0

  name_prefix = "${var.name}-"
  assume_role_policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Action    = "sts:AssumeRole"
      Principal = { Service = "ec2.amazonaws.com" }
    }]
  })
}

resource "aws_iam_role_policy_attachment" "ssm" {
  count = var.enable_ssm ? 1 : 0

  role       = aws_iam_role.instance[0].name
  policy_arn = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
}

resource "aws_iam_instance_profile" "instance" {
  count = var.enable_ssm ? 1 : 0

  name_prefix = "${var.name}-"
  role        = aws_iam_role.instance[0].name
}

resource "aws_instance" "surfmonkey" {
  ami                         = coalesce(var.ami_id, one(data.aws_ami.ubuntu[*].id))
  instance_type               = var.instance_type
  subnet_id                   = var.subnet_id
  vpc_security_group_ids      = [aws_security_group.surfmonkey.id]
  iam_instance_profile        = one(aws_iam_instance_profile.instance[*].name)
  associate_public_ip_address = var.associate_public_ip

  user_data = templatefile("${path.module}/cloud-init.yaml.tftpl", {
    environment    = local.environment
    package_url    = local.package_url
    package_sha256 = var.package_sha256
  })
  user_data_replace_on_change = true

  # IMDSv2 only, and one hop: a page the browser renders cannot reach the
  # instance's credentials through the metadata service.
  metadata_options {
    http_endpoint               = "enabled"
    http_tokens                 = "required"
    http_put_response_hop_limit = 1
  }

  root_block_device {
    volume_type = "gp3"
    volume_size = var.root_volume_gb
    encrypted   = true
  }

  tags = { Name = var.name }

  lifecycle {
    precondition {
      condition     = var.ami_id != "" || var.surfmonkey_version != ""
      error_message = "Set surfmonkey_version (the release to install), or ami_id (an image that already has Surfmonkey)."
    }
  }
}

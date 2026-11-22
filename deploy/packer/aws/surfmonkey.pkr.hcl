# Builds an Amazon Machine Image of Ubuntu 24.04 with Surfmonkey installed from
# its release package, for amd64 and arm64 (Graviton). Run it once per
# architecture:
#
#   packer init .
#   packer build -var surfmonkey_version=1.0.0 -var architecture=amd64 .
#
# See README.md in this directory for what the image contains and how it behaves
# on first boot.

packer {
  required_version = ">= 1.9.0"

  required_plugins {
    amazon = {
      source  = "github.com/hashicorp/amazon"
      version = ">= 1.3.0"
    }
  }
}

variable "surfmonkey_version" {
  description = "Release to install, without the v prefix (1.2.3)."
  type        = string

  validation {
    condition     = can(regex("^[0-9]+\\.[0-9]+\\.[0-9]+(-[0-9A-Za-z.]+)?$", var.surfmonkey_version))
    error_message = "The surfmonkey_version looks like 1.2.3 or 1.2.3-rc.1, without a v prefix."
  }
}

variable "package_sha256" {
  description = "SHA-256 of the .deb for this architecture, from the release's signed SHA256SUMS. Empty reads SHA256SUMS from the release the .deb comes from, which only catches a damaged download."
  type        = string
  default     = ""

  validation {
    condition     = var.package_sha256 == "" || can(regex("^[0-9a-f]{64}$", var.package_sha256))
    error_message = "The package_sha256 is 64 lowercase hexadecimal digits."
  }
}

variable "architecture" {
  description = "amd64 or arm64."
  type        = string
  default     = "amd64"

  validation {
    condition     = contains(["amd64", "arm64"], var.architecture)
    error_message = "The architecture is amd64 or arm64."
  }
}

variable "region" {
  description = "Region the image is built in."
  type        = string
  default     = "us-east-1"
}

variable "ami_regions" {
  description = "Regions the finished image is copied to."
  type        = list(string)
  default     = []
}

variable "public" {
  description = "Make the image and its snapshot public. Anyone can then launch it, so only do it for images that hold nothing of yours: this one holds the release package and nothing else."
  type        = bool
  default     = false
}

variable "instance_type" {
  description = "Instance type of the build machine. Empty picks t3.large (amd64) or t4g.large (arm64)."
  type        = string
  default     = ""
}

variable "subnet_id" {
  description = "Subnet of the build machine. Empty uses the default VPC."
  type        = string
  default     = ""
}

variable "name_prefix" {
  description = "Prefix of the image name."
  type        = string
  default     = "surfmonkey"
}

locals {
  instance_type = var.instance_type != "" ? var.instance_type : (var.architecture == "arm64" ? "t4g.large" : "t3.large")
  ami_name      = "${var.name_prefix}-${var.surfmonkey_version}-ubuntu-24.04-${var.architecture}-${formatdate("YYYYMMDD-hhmmss", timestamp())}"
  tags = {
    Application       = "surfmonkey"
    SurfmonkeyVersion = var.surfmonkey_version
    Architecture      = var.architecture
    BaseImage         = "ubuntu-24.04"
  }
}

source "amazon-ebs" "surfmonkey" {
  region          = var.region
  instance_type   = local.instance_type
  subnet_id       = var.subnet_id
  ami_name        = local.ami_name
  ami_description = "Surfmonkey ${var.surfmonkey_version}, headless Chromium as an HTTP API, on Ubuntu 24.04 (${var.architecture})"
  ami_regions     = var.ami_regions
  ami_groups      = var.public ? ["all"] : []
  snapshot_groups = var.public ? ["all"] : []

  # Canonical's newest Ubuntu 24.04 server image of the architecture.
  source_ami_filter {
    filters = {
      name                = "ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-${var.architecture}-server-*"
      root-device-type    = "ebs"
      virtualization-type = "hvm"
    }
    owners      = ["099720109477"] # Canonical
    most_recent = true
  }

  ssh_username = "ubuntu"

  # Instances launched from the image answer to IMDSv2 only, and a page the
  # browser renders cannot reach the instance's credentials in one hop.
  imds_support = "v2.0"
  metadata_options {
    http_endpoint               = "enabled"
    http_tokens                 = "required"
    http_put_response_hop_limit = 1
  }

  launch_block_device_mappings {
    device_name           = "/dev/sda1"
    volume_size           = 30
    volume_type           = "gp3"
    delete_on_termination = true
  }

  tags          = local.tags
  snapshot_tags = local.tags
}

build {
  name    = "surfmonkey"
  sources = ["source.amazon-ebs.surfmonkey"]

  provisioner "shell" {
    inline = ["mkdir -p /tmp/surfmonkey-files"]
  }

  provisioner "file" {
    source      = "${path.root}/files/"
    destination = "/tmp/surfmonkey-files"
  }

  provisioner "shell" {
    script          = "${path.root}/provision.sh"
    execute_command = "sudo -E bash '{{ .Path }}'"
    environment_vars = [
      "SURFMONKEY_VERSION=${var.surfmonkey_version}",
      "SURFMONKEY_DEB_SHA256=${var.package_sha256}",
    ]
  }

  post-processor "manifest" {
    output     = "${path.root}/manifest.json"
    strip_path = true
  }
}

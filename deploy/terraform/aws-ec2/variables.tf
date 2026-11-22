variable "allowed_cidrs" {
  description = "CIDR blocks that may reach the API, for example [\"203.0.113.0/24\"]. There is no default on purpose: the API key is the only protection the server itself has, and it should not be the only one."
  type        = list(string)

  validation {
    condition     = length(var.allowed_cidrs) > 0 && alltrue([for c in var.allowed_cidrs : can(cidrhost(c, 0))])
    error_message = "allowed_cidrs needs at least one valid CIDR block, such as 203.0.113.0/24."
  }
}

variable "surfmonkey_version" {
  description = "Release to install from GitHub, without the v prefix (1.2.3). Needed unless ami_id names an image that already has Surfmonkey."
  type        = string
  default     = ""

  validation {
    condition     = var.surfmonkey_version == "" || can(regex("^[0-9]+\\.[0-9]+\\.[0-9]+(-[0-9A-Za-z.]+)?$", var.surfmonkey_version))
    error_message = "surfmonkey_version looks like 1.2.3 or 1.2.3-rc.1, without a v prefix."
  }
}

variable "package_sha256" {
  description = "SHA-256 of the .deb, from the release's signed SHA256SUMS. When set, the instance refuses a download that does not match."
  type        = string
  default     = ""

  validation {
    condition     = var.package_sha256 == "" || can(regex("^[0-9a-f]{64}$", var.package_sha256))
    error_message = "package_sha256 is 64 lowercase hexadecimal digits."
  }
}

variable "ami_id" {
  description = "An image that already has Surfmonkey (the AMI that deploy/packer builds). Empty installs the release package on the latest Canonical Ubuntu 24.04 at first boot."
  type        = string
  default     = ""
}

variable "architecture" {
  description = "CPU architecture of the instance type: amd64 or arm64 (Graviton). It picks the Ubuntu image and the package."
  type        = string
  default     = "amd64"

  validation {
    condition     = contains(["amd64", "arm64"], var.architecture)
    error_message = "architecture is amd64 or arm64."
  }
}

variable "instance_type" {
  description = "EC2 instance type. Chromium wants memory: 8 GiB (t3.large, 2 vCPU) carries about 6 slots; use a t4g or m7g type with architecture = \"arm64\"."
  type        = string
  default     = "t3.large"
}

variable "slots" {
  description = "Browser slots, security.maxConcurrentRequests: requests that may use a browser page at the same time. Roughly one core and 1.5 GiB per slot."
  type        = number
  default     = 6

  validation {
    condition     = var.slots >= 1 && var.slots == floor(var.slots)
    error_message = "slots is a whole number of at least 1."
  }
}

variable "port" {
  description = "TCP port the API listens on."
  type        = number
  default     = 9876
}

variable "api_key" {
  description = "API key clients send as a bearer token. Empty generates one; terraform output -raw api_key shows it. It is kept in the state and in the instance's user data, so protect both."
  type        = string
  default     = null
  sensitive   = true
}

variable "extra_environment" {
  description = "More SURFMONKEY_* settings for the service, for example { SURFMONKEY_SESSIONS_MAX = \"32\" }. surfmonkey config env lists them all."
  type        = map(string)
  default     = {}

  validation {
    condition     = alltrue([for k in keys(var.extra_environment) : can(regex("^SURFMONKEY_[A-Z0-9_]+$", k))])
    error_message = "Every name in extra_environment starts with SURFMONKEY_ and uses capitals, digits and underscores."
  }

  validation {
    condition     = alltrue([for v in values(var.extra_environment) : !can(regex("[\\n\\r\"\\\\]", v))])
    error_message = "A value in extra_environment holds no line break, double quote or backslash: it ends up in a systemd environment file."
  }
}

variable "root_volume_gb" {
  description = "Size of the encrypted root volume. It holds the unpacked browser (about 400 MB), the job database and downloads."
  type        = number
  default     = 30
}

variable "vpc_id" {
  description = "VPC for the security group. Null uses the account's default VPC; give subnet_id as well when you set it."
  type        = string
  default     = null
}

variable "subnet_id" {
  description = "Subnet for the instance. Null lets AWS pick one in the default VPC."
  type        = string
  default     = null
}

variable "associate_public_ip" {
  description = "Give the instance a public address. Turn it off behind a load balancer or a VPN."
  type        = bool
  default     = true
}

variable "enable_ssm" {
  description = "Attach the AmazonSSMManagedInstanceCore policy so that Session Manager can open a shell. The instance has no SSH key and no port 22 either way."
  type        = bool
  default     = true
}

variable "region" {
  description = "AWS region."
  type        = string
  default     = "us-east-1"
}

variable "name" {
  description = "Name of the instance and prefix of the other resources."
  type        = string
  default     = "surfmonkey"
}

variable "tags" {
  description = "Tags for every resource."
  type        = map(string)
  default     = {}
}

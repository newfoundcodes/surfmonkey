variable "project_id" {
  description = "Google Cloud project that gets the service."
  type        = string
}

variable "surfmonkey_version" {
  description = "Image tag to run, without the v prefix (1.2.3). Ignored when image is set."
  type        = string
  default     = ""

  validation {
    condition     = var.surfmonkey_version == "" || can(regex("^[0-9]+\\.[0-9]+\\.[0-9]+(-[0-9A-Za-z.]+)?$", var.surfmonkey_version))
    error_message = "surfmonkey_version looks like 1.2.3 or 1.2.3-rc.1, without a v prefix."
  }
}

variable "image" {
  description = "A complete image reference, to run another build or a copy in your own Artifact Registry. Empty runs ghcr.io/newfoundcodes/surfmonkey:<surfmonkey_version>."
  type        = string
  default     = ""
}

variable "proxy_ghcr_in_artifact_registry" {
  description = "Pull the image through an Artifact Registry remote repository for ghcr.io, which Google recommends over pulling ghcr.io directly: it caches the layers, so a ghcr.io outage does not stop new instances."
  type        = bool
  default     = false
}

variable "allow_unauthenticated" {
  description = "Let anyone on the internet invoke the service (the API key still protects it). Off, only principals with roles/run.invoker can call it, with an identity token."
  type        = bool
  default     = false
}

variable "cpu" {
  description = "vCPUs per instance: 1, 2, 4, 6 or 8. Rendering wants two or more."
  type        = string
  default     = "2"
}

variable "memory" {
  description = "Memory per instance, for example 4Gi. Cloud Run keeps the whole file system in memory, so Chromium's buffers and downloads count against it too."
  type        = string
  default     = "4Gi"
}

variable "slots" {
  description = "Browser slots per instance, security.maxConcurrentRequests, and the number of requests Cloud Run sends to one instance at a time. Roughly one core and 1.5 GiB per slot."
  type        = number
  default     = 4

  validation {
    condition     = var.slots >= 1 && var.slots == floor(var.slots)
    error_message = "slots is a whole number of at least 1."
  }
}

variable "min_instances" {
  description = "Instances kept running. 0 scales to zero: a request after an idle spell waits for a cold start, and sessions and queued jobs are lost with the instance."
  type        = number
  default     = 1

  validation {
    condition     = var.min_instances >= 0 && var.min_instances == floor(var.min_instances)
    error_message = "min_instances is a whole number of at least 0, and at most max_instances."
  }
}

variable "max_instances" {
  description = "Upper bound of the autoscaler. Sessions and jobs belong to the instance that created them: use 1 when clients keep sessions or jobs across requests (see the README)."
  type        = number
  default     = 3

  validation {
    condition     = var.max_instances >= 1 && var.max_instances == floor(var.max_instances)
    error_message = "max_instances is a whole number of at least 1."
  }
}

variable "request_timeout_seconds" {
  description = "Longest request Cloud Run lets run (up to 3600). Keep it above limits.maxOperationTimeout, which is 5 minutes by default: the default here leaves a little over."
  type        = number
  default     = 330

  validation {
    condition     = var.request_timeout_seconds >= 1 && var.request_timeout_seconds <= 3600 && var.request_timeout_seconds == floor(var.request_timeout_seconds)
    error_message = "request_timeout_seconds is a whole number from 1 to 3600, the longest request Cloud Run allows."
  }
}

variable "api_key" {
  description = "API key clients send as a bearer token. Empty generates one and keeps it in Secret Manager; it is also in the Terraform state."
  type        = string
  default     = null
  sensitive   = true
}

variable "extra_environment" {
  description = "More SURFMONKEY_* settings, for example { SURFMONKEY_SESSIONS_MAX = \"16\" }. surfmonkey config env lists them all."
  type        = map(string)
  default     = {}

  validation {
    condition     = alltrue([for k in keys(var.extra_environment) : can(regex("^SURFMONKEY_[A-Z0-9_]+$", k))])
    error_message = "Every name in extra_environment starts with SURFMONKEY_ and uses capitals, digits and underscores."
  }

  # The example sets these itself, and the service would stop answering, or
  # Cloud Run would refuse the duplicate, if extra_environment set them too.
  validation {
    condition     = !anytrue([for k in keys(var.extra_environment) : contains(["SURFMONKEY_SECURITY_API_KEYS", "SURFMONKEY_SERVER_HOST", "SURFMONKEY_SERVER_PORT"], k)])
    error_message = "SURFMONKEY_SECURITY_API_KEYS, SURFMONKEY_SERVER_HOST and SURFMONKEY_SERVER_PORT are set by this example: use api_key for the key; the service listens on 0.0.0.0:9876 on Cloud Run."
  }
}

variable "enable_apis" {
  description = "Enable the Google APIs the service needs (Cloud Run, Secret Manager, Artifact Registry). Turn off when they are managed elsewhere."
  type        = bool
  default     = true
}

variable "deletion_protection" {
  description = "Refuse to delete the service with terraform destroy. Off here so that an experiment can be cleaned up."
  type        = bool
  default     = false
}

variable "region" {
  description = "Region of the service."
  type        = string
  default     = "us-central1"
}

variable "name" {
  description = "Name of the service and prefix of the other resources."
  type        = string
  default     = "surfmonkey"
}

variable "labels" {
  description = "Labels for the resources that take them."
  type        = map(string)
  default     = {}
}

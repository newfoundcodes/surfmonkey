provider "google" {
  project = var.project_id
  region  = var.region
}

locals {
  port = 9876

  ghcr_image = "ghcr.io/newfoundcodes/surfmonkey:${var.surfmonkey_version}"
  image = (
    var.image != "" ? var.image :
    var.proxy_ghcr_in_artifact_registry ? "${var.region}-docker.pkg.dev/${var.project_id}/${var.name}-ghcr/newfoundcodes/surfmonkey:${var.surfmonkey_version}" :
    local.ghcr_image
  )

  api_key = var.api_key != null ? var.api_key : random_password.api_key.result

  # The settings that differ from the image's own configuration. The image
  # already listens on 0.0.0.0:9876, logs JSON to stdout and keeps its
  # sandbox fallback (the platform decides whether Chromium's sandbox can
  # start; GET /api/v1/system/info says which one happened).
  environment = merge(
    {
      SURFMONKEY_SECURITY_MAX_CONCURRENT_REQUESTS = tostring(var.slots)
      # Cloud Run does not allow a volume under /dev, so /dev/shm stays as the
      # platform made it. Chromium keeps its buffers in /tmp instead, which on
      # Cloud Run is memory too (it counts against the instance's memory), and
      # the guard that watches the free space of /dev/shm has nothing to do.
      SURFMONKEY_BROWSER_ARGS                     = "--disable-dev-shm-usage"
      SURFMONKEY_LIMITS_GUARDS_MIN_FREE_SHM_BYTES = "0"
      # Cloud Run sends SIGTERM and kills the instance 10 seconds later, while
      # the server waits up to 20 seconds by default for requests to finish:
      # finish the shutdown (browsers included) inside the grace period.
      SURFMONKEY_SERVER_SHUTDOWN_TIMEOUT = "8s"
    },
    var.extra_environment,
  )
}

resource "google_project_service" "apis" {
  for_each = var.enable_apis ? toset(["run.googleapis.com", "secretmanager.googleapis.com", "artifactregistry.googleapis.com"]) : toset([])

  service            = each.value
  disable_on_destroy = false
}

resource "random_password" "api_key" {
  length  = 40
  special = false
}

resource "google_secret_manager_secret" "api_key" {
  secret_id = "${var.name}-api-key"
  labels    = var.labels

  replication {
    auto {}
  }

  depends_on = [google_project_service.apis]
}

resource "google_secret_manager_secret_version" "api_key" {
  secret      = google_secret_manager_secret.api_key.id
  secret_data = local.api_key
}

resource "google_service_account" "run" {
  account_id   = var.name
  display_name = "Surfmonkey on Cloud Run"
}

resource "google_secret_manager_secret_iam_member" "run" {
  secret_id = google_secret_manager_secret.api_key.id
  role      = "roles/secretmanager.secretAccessor"
  member    = "serviceAccount:${google_service_account.run.email}"
}

# Cloud Run pulls public ghcr.io images itself and caches them for an hour. A
# remote repository keeps a copy in Artifact Registry, which Google recommends
# for production.
resource "google_artifact_registry_repository" "ghcr" {
  count = var.proxy_ghcr_in_artifact_registry ? 1 : 0

  repository_id = "${var.name}-ghcr"
  location      = var.region
  format        = "DOCKER"
  mode          = "REMOTE_REPOSITORY"
  description   = "ghcr.io, for Surfmonkey"
  labels        = var.labels

  remote_repository_config {
    docker_repository {
      custom_repository {
        uri = "https://ghcr.io"
      }
    }
  }

  depends_on = [google_project_service.apis]
}

resource "google_cloud_run_v2_service" "surfmonkey" {
  name                = var.name
  location            = var.region
  ingress             = "INGRESS_TRAFFIC_ALL"
  deletion_protection = var.deletion_protection
  labels              = var.labels

  template {
    service_account = google_service_account.run.email
    timeout         = "${var.request_timeout_seconds}s"

    # The second generation runs a full Linux kernel, which Chromium needs.
    execution_environment = "EXECUTION_ENVIRONMENT_GEN2"

    # One request per browser slot, no more.
    max_instance_request_concurrency = var.slots

    # Best effort: sends a client that keeps cookies back to the instance that
    # holds its session.
    session_affinity = true

    scaling {
      min_instance_count = var.min_instances
      max_instance_count = var.max_instances
    }

    containers {
      image = local.image

      ports {
        container_port = local.port
      }

      resources {
        limits = {
          cpu    = var.cpu
          memory = var.memory
        }
        # Keep the CPU between requests: the browser pool, job callbacks and
        # session timers work in the background. false is "CPU always
        # allocated" in the console (billing per instance, not per request).
        cpu_idle          = false
        startup_cpu_boost = true
      }

      env {
        name = "SURFMONKEY_SECURITY_API_KEYS"
        value_source {
          secret_key_ref {
            secret  = google_secret_manager_secret.api_key.secret_id
            version = google_secret_manager_secret_version.api_key.version
          }
        }
      }

      dynamic "env" {
        for_each = local.environment
        content {
          name  = env.key
          value = env.value
        }
      }

      # /readyz needs a healthy browser: an instance that cannot render never
      # gets traffic. /livez only restarts a process that has hung.
      startup_probe {
        http_get {
          path = "/readyz"
          port = local.port
        }
        period_seconds    = 5
        timeout_seconds   = 3
        failure_threshold = 24
      }

      liveness_probe {
        http_get {
          path = "/livez"
          port = local.port
        }
        period_seconds    = 30
        timeout_seconds   = 5
        failure_threshold = 3
      }
    }
  }

  depends_on = [
    google_project_service.apis,
    google_secret_manager_secret_iam_member.run,
  ]

  lifecycle {
    precondition {
      condition     = var.image != "" || var.surfmonkey_version != ""
      error_message = "Set surfmonkey_version (the image tag to run), or image (a complete image reference)."
    }
    precondition {
      condition     = var.min_instances <= var.max_instances
      error_message = "min_instances cannot be more than max_instances."
    }
  }
}

resource "google_cloud_run_v2_service_iam_member" "public" {
  count = var.allow_unauthenticated ? 1 : 0

  project  = google_cloud_run_v2_service.surfmonkey.project
  location = google_cloud_run_v2_service.surfmonkey.location
  name     = google_cloud_run_v2_service.surfmonkey.name
  role     = "roles/run.invoker"
  member   = "allUsers"
}

output "url" {
  description = "Base URL of the service (HTTPS, terminated by Cloud Run)."
  value       = google_cloud_run_v2_service.surfmonkey.uri
}

output "api_key_secret" {
  description = "Secret Manager secret that holds the API key: gcloud secrets versions access latest --secret <name>."
  value       = google_secret_manager_secret.api_key.secret_id
}

output "api_key" {
  description = "The API key. Send it as X-API-Key: while Cloud Run checks IAM (the default), it takes the Authorization header for the Google identity token. terraform output -raw api_key"
  value       = local.api_key
  sensitive   = true
}

output "image" {
  description = "The image the service runs."
  value       = local.image
}

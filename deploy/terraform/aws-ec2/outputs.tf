output "instance_id" {
  description = "The instance. aws ssm start-session --target <id> opens a shell when enable_ssm is on."
  value       = aws_instance.surfmonkey.id
}

output "url" {
  description = "Base URL of the API. It answers once the package is installed, a minute or two after the instance starts; there is no TLS on it, so put a load balancer or a reverse proxy in front for anything but a private network."
  value       = "http://${coalesce(aws_instance.surfmonkey.public_ip, aws_instance.surfmonkey.private_ip)}:${var.port}"
}

output "api_key" {
  description = "The API key to send as Authorization: Bearer <key>. terraform output -raw api_key"
  value       = local.api_key
  sensitive   = true
}

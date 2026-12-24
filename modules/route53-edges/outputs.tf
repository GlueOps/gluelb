output "zone" {
  description = "The zone value for edge.yaml and the Helm chart."
  value       = var.zone
}

output "health_check_ids" {
  description = "Health check IDs by edge name, for alerts. Empty without health checks."
  value       = { for name, check in aws_route53_health_check.edge : name => check.id }
}

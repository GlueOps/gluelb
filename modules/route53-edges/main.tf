data "aws_route53_zone" "this" {
  zone_id = var.hosted_zone_id

  lifecycle {
    postcondition {
      condition     = self.private_zone != true
      error_message = "The hosted zone is private. Clusters and Let's Encrypt must be able to look up these records."
    }
    # The provider would otherwise add the hosted zone's name to ours.
    postcondition {
      condition     = endswith(".${var.zone}", ".${trimsuffix(self.name, ".")}")
      error_message = "zone must be ${trimsuffix(self.name, ".")}, the name of the hosted zone, or a name below it."
    }
  }
}

resource "aws_route53_record" "address" {
  for_each = var.edges

  zone_id = data.aws_route53_zone.this.zone_id
  name    = "*.${each.key}.${var.zone}"
  type    = "A"
  ttl     = 60
  records = [each.value.ip]
}

# Also for edges that are not active yet: Route53 takes a new health check for healthy until it has results.
resource "aws_route53_health_check" "edge" {
  for_each = var.health_checks ? var.edges : {}

  type              = "TCP"
  ip_address        = each.value.ip
  port              = 443 # opens only once the edge can serve
  request_interval  = 10
  failure_threshold = 3
  tags              = { Name = "gluelb ${each.key}.${var.zone}" }

  lifecycle {
    create_before_destroy = true # records must let go of a check before it is deleted
  }
}

resource "aws_route53_record" "pool" {
  for_each = { for name, edge in var.edges : name => edge if edge.active }

  zone_id                          = data.aws_route53_zone.this.zone_id
  name                             = "_gluelb._tcp.${var.zone}"
  type                             = "SRV"
  ttl                              = 60
  records                          = ["0 0 7000 connect.${each.key}.${var.zone}"]
  set_identifier                   = each.key
  multivalue_answer_routing_policy = true
  health_check_id                  = var.health_checks ? aws_route53_health_check.edge[each.key].id : null

  depends_on = [aws_route53_record.address] # resolvers remember for minutes that a name did not exist
}

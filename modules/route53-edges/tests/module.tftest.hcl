mock_provider "aws" {
  mock_data "aws_route53_zone" {
    defaults = { name = "example.com" }
  }
}

variables {
  hosted_zone_id = "Z0123456789"
  zone           = "edge.example.com"
  edges = {
    hetzner-nbg1 = { ip = "203.0.113.11" }
    aws-fra1     = { ip = "203.0.113.12", active = false }
  }
}

run "records" {
  assert {
    condition     = aws_route53_record.address["aws-fra1"].name == "*.aws-fra1.edge.example.com" && aws_route53_record.address["aws-fra1"].records == toset(["203.0.113.12"])
    error_message = "An inactive edge needs its address, to get a certificate."
  }
  assert {
    condition     = keys(aws_route53_record.pool) == ["hetzner-nbg1"]
    error_message = "Only active edges belong in the pool."
  }
  assert {
    condition     = aws_route53_record.pool["hetzner-nbg1"].name == "_gluelb._tcp.edge.example.com" && aws_route53_record.pool["hetzner-nbg1"].records == toset(["0 0 7000 connect.hetzner-nbg1.edge.example.com"])
    error_message = "Clusters look for this record."
  }
  assert {
    condition     = aws_route53_record.pool["hetzner-nbg1"].health_check_id == aws_route53_health_check.edge["hetzner-nbg1"].id && length(output.health_check_ids) == 2
    error_message = "Every edge needs its own health check."
  }
  assert {
    condition     = aws_route53_record.pool["hetzner-nbg1"].multivalue_answer_routing_policy && aws_route53_record.pool["hetzner-nbg1"].ttl == 60
    error_message = "Clusters need every healthy edge, and must notice a dead one soon."
  }
  assert {
    condition     = aws_route53_health_check.edge["hetzner-nbg1"].port == 443 && aws_route53_health_check.edge["hetzner-nbg1"].type == "TCP" && aws_route53_health_check.edge["hetzner-nbg1"].ip_address == "203.0.113.11"
    error_message = "Port 80 answers before an edge is ready, and HTTP checks would fail."
  }
}

run "without_health_checks" {
  variables {
    health_checks = false
  }
  assert {
    condition     = length(aws_route53_health_check.edge) == 0 && aws_route53_record.pool["hetzner-nbg1"].health_check_id == null
    error_message = "There should be no health checks."
  }
}

run "zone_can_be_the_hosted_zone" {
  variables {
    zone = "example.com"
  }
}

run "zone_outside_the_hosted_zone" {
  command = plan
  variables {
    zone = "edge.notexample.com"
  }
  expect_failures = [data.aws_route53_zone.this]
}

run "bad_name" {
  command = plan
  variables {
    edges = { "a.b" = { ip = "203.0.113.11" } }
  }
  expect_failures = [var.edges]
}

run "bad_ip" {
  command = plan
  variables {
    edges = { e1 = { ip = "2001:db8::1" } }
  }
  expect_failures = [var.edges]
}

run "eight_active_edges" {
  command = plan
  variables {
    edges = merge({ for i in range(8) : "e${i}" => { ip = "203.0.113.${i}" } }, { spare = { ip = "203.0.113.9", active = false } })
  }
}

run "nine_active_edges" {
  command = plan
  variables {
    edges = { for i in range(9) : "e${i}" => { ip = "203.0.113.${i}" } }
  }
  expect_failures = [var.edges]
}

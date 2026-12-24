variable "hosted_zone_id" {
  description = "ID of the public Route53 hosted zone to create the records in."
  type        = string
}

variable "zone" {
  description = "The edges' DNS zone, as in edge.yaml. The hosted zone's own name, or a name below it."
  type        = string

  validation {
    condition     = var.zone == lower(trimsuffix(var.zone, "."))
    error_message = "Write zone in lowercase and without a dot at the end."
  }
}

variable "edges" {
  description = "The edges, by name as in edge.yaml. Set active to false until an edge logs \"edge ready\", and before you retire it. At most 8 can be active."
  type = map(object({
    ip     = string
    active = optional(bool, true)
  }))

  validation {
    condition     = alltrue([for name in keys(var.edges) : can(regex("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$", name))])
    error_message = "An edge's name can have lowercase letters, digits and hyphens, and at most 63 characters."
  }
  validation {
    condition     = alltrue([for edge in values(var.edges) : can(cidrnetmask("${edge.ip}/32"))])
    error_message = "ip must be the edge's public IPv4 address."
  }
  validation {
    condition     = length([for edge in values(var.edges) : edge if edge.active]) <= 8
    error_message = "At most 8 edges can be active: Route53 returns no more, and clusters would leave the edges it left out."
  }
}

variable "health_checks" {
  description = "Let Route53 take an edge out of use while it does not answer, so that its load balancers move to a free edge. Turn this off if a cluster does not use external-dns: its records would keep pointing at the old edge. Route53 charges monthly for each check."
  type        = bool
  default     = true
}

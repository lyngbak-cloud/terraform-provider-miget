---
page_title: "Switching between miget and lyngbak"
subcategory: ""
description: |-
  Move existing state between the miget and lyngbak provider addresses without recreating objects.
---

# Switching between miget and lyngbak

The same provider is published under two registry addresses, `lyngbak-cloud/miget` with `miget_*` resource types and `lyngbak-cloud/lyngbak` with `lyngbak_*` resource types. Resource schemas are identical, so state can move from one to the other without recreating anything.

The two prefixes must never manage the same object. Each object belongs to exactly one of them at any time; if both manage it, one of them will destroy or overwrite the work of the other.

## Minimum versions

- Terraform 1.8 or later for the cross-type `moved` block.
- OpenTofu 1.12.5 supports the cross-type `moved` block (verified end to end).
- Terraform 1.5 to 1.7 and OpenTofu releases older than 1.12 are untested for cross-type `moved`; use the fallback below there.

## Moving with `moved`

Declare the new provider, rename the resource type in configuration, and add a `moved` block per resource. For each object, the block maps the old address to the new one:

```terraform
moved {
  from = miget_app.web
  to   = lyngbak_app.web
}

resource "lyngbak_app" "web" {
  label        = "web"
  service_name = "web"
  project_id   = lyngbak_project.main.id
  resource_id  = lyngbak_resource.main.id
}
```

Run `terraform init -upgrade` and `terraform plan`. The plan shows each move and no other change. Apply it.

To go in the other direction, swap the two types:

```terraform
moved {
  from = lyngbak_app.web
  to   = miget_app.web
}
```

Remove the `moved` blocks after the move has been applied.

## Fallback without `moved`

Where cross-type `moved` is not available, drop the object from state without destroying it and import it under the new type in the same apply:

```terraform
removed {
  from = miget_app.web

  lifecycle {
    destroy = false
  }
}

import {
  to = lyngbak_app.web
  id = "<uuid>"
}

resource "lyngbak_app" "web" {
  label        = "web"
  service_name = "web"
  project_id   = lyngbak_project.main.id
  resource_id  = lyngbak_resource.main.id
}
```

The import ID of each resource is shown on its documentation page. Write-only values such as secret file text and registry tokens are not returned by the API, so they are empty after an import until the next apply sets them from configuration.

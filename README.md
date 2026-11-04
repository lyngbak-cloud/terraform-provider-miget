# Miget Terraform provider

Terraform and OpenTofu provider for the Miget PaaS API. It is published under two registry addresses with identical schemas:

- `registry.terraform.io/lyngbak-cloud/miget` with `miget_*` resource types
- `registry.terraform.io/lyngbak-cloud/lyngbak` with `lyngbak_*` resource types

## Usage

```terraform
terraform {
  required_providers {
    miget = {
      source = "lyngbak-cloud/miget"
    }
  }
}

provider "miget" {}
```

Credentials come from the environment:

```
export MIGET_API_TOKEN=...
export MIGET_WORKSPACE_ID=...
export MIGET_API_URL=...
```

`MIGET_API_URL` is optional and defaults to the production API.

Resource, data source and guide documentation is in [docs/](docs/). To move between the two addresses, see the [switching guide](docs/guides/switching-between-lyngbak-and-miget.md).

## Development

Unit tests:

```
go vet ./... && go test ./...
```

Acceptance tests create real objects and must only run against a development API, never production. Put the API credentials in one env file and the fixture compute resource ID (`MIGET_ACC_RESOURCE_ID`) in another, then:

```
make tools
set -a; . ./dev.env; . ./dev-acc.env; set +a
make testacc
make sweep
```

`make testacc-tofu` runs the same tests with OpenTofu. Regenerate the docs with `make docs`.

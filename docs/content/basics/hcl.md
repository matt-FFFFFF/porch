+++
title = "HCL Configuration"
weight = 5
+++

As well as YAML, Porch can read workflows written in HCL, the configuration language used by Terraform.
HCL adds variables, locals, functions and `dynamic` blocks, so you can generate commands rather than repeat them.

## Running an HCL configuration

An HCL configuration is a directory of `*.porch.hcl` files. Porch loads every `*.porch.hcl` file in the directory as one configuration.

```bash
# A local directory
porch run -f ./ci

# A *.porch.hcl file: every *.porch.hcl file in its directory is loaded
porch run -f ./ci/main.porch.hcl

# A remote configuration, using go-getter syntax
porch run -f "git::https://github.com/yourorg/yourrepo//ci/main.porch.hcl?ref=main"
```

Porch treats a `-f` value as HCL when it is a local directory or ends in `.porch.hcl`. Anything else is read as YAML, so you can mix the two:

```bash
porch run -f setup.yaml -f ./ci
```

## Workflows

Each `workflow` block becomes a serial batch, just like a YAML file. Its `command` blocks take the same attributes as the YAML commands; nested commands are nested `command` blocks rather than a `commands` list.

```hcl
workflow "build" {
  name        = "Build and Test"
  description = "Optional description"

  command {
    type         = "shell"
    name         = "Build"
    command_line = "go build ./..."
  }

  command {
    type = "parallel"
    name = "Checks"

    command {
      type         = "shell"
      name         = "Test"
      command_line = "go test ./..."
    }

    command {
      type         = "shell"
      name         = "Vet"
      command_line = "go vet ./..."
    }
  }
}
```

A workflow can also set `mask = ["NAME", ...]`, the HCL form of the YAML `mask` list: the values of those environment variables are masked in all output (see [Output Control](../../output/#secret-masking)). The names from every workflow apply to the whole run.

If a configuration has several workflows, they run one after another in order of their labels (`workflow "<label>"`).

A workflow can also take `for_each`, to make one workflow for each element of a map or set. Inside it, `each.key` and `each.value` hold the current element. The workflows it makes run in order of their keys:

```hcl
workflow "deploy" {
  for_each = toset(["staging", "production"])
  name     = "Deploy ${each.value}"

  command {
    type         = "shell"
    name         = "Deploy"
    command_line = "./deploy.sh ${each.value}"
  }
}
```

Run `porch config <type> --hcl` to print an HCL example for any command type.

## Variables and locals

```hcl
variable "environment" {
  type    = string
  default = "development"
}

locals {
  build_env = {
    APP_ENV = var.environment
  }
}

workflow "deploy" {
  name = "Deploy to ${var.environment}"

  command {
    type         = "shell"
    name         = "Deploy"
    env          = local.build_env
    command_line = "./deploy.sh"
  }
}
```

Set variables on the command line with `--var`, or from a `.tfvars` or `.tfvars.json` file with `--var-file`. Values given with `--var` take precedence over values from a file.

```bash
porch run -f ./ci --var environment=production
porch run -f ./ci --var-file prod.tfvars
porch run -f ./ci --var 'packages=["./cmd/...", "./internal/..."]'
```

Setting a variable that the configuration does not declare is an error.

## Generating commands with `dynamic`

```hcl
variable "packages" {
  type    = list(string)
  default = ["./cmd/...", "./internal/..."]
}

workflow "test" {
  name = "Tests"

  command {
    type = "parallel"
    name = "Packages"

    dynamic "command" {
      for_each = var.packages
      content {
        type         = "shell"
        name         = "go test ${command.value}"
        command_line = "go test ${command.value}"
      }
    }
  }
}
```

## Disabling a command

Set `enabled = false` to leave a command out. Disabled commands are not built, so they do not appear in the results. Combine this with a variable to switch commands on and off:

```hcl
command {
  type         = "shell"
  name         = "Integration tests"
  command_line = "go test -tags integration ./..."
  enabled      = var.run_integration_tests
}
```

## Exploring a configuration

`porch hcl console` loads a configuration and lets you evaluate expressions interactively:

```text
$ porch hcl console -d ./ci --var environment=staging
Entering debugging mode, press `quit` or `exit` or Ctrl+C to quit.
debug> var.environment
staging
debug> local.build_env
{APP_ENV: staging}
```

## Checking a configuration

`porch validate` and `porch plan` work with HCL configurations too, and take the same `--var` and `--var-file` flags. `porch plan` shows each command after the variables, locals and `dynamic` blocks have been evaluated, so you can check what a configuration generates before it runs:

```bash
porch plan -f ./ci --var environment=staging
porch plan -f ./ci --var environment=staging --out plan.json
porch apply plan.json
```

The variables are evaluated when the plan is made. `porch apply` does not take `--var` or `--var-file`. See [Plan and Apply]({{% relref "plan-apply" %}}).

## Differences from YAML

- Command groups (`command_groups` and `command_group`) are not available in HCL. Use locals and `dynamic` blocks to reuse commands.
- `enabled` is only available in HCL.

See `examples/hcl/` in the repository for complete examples.

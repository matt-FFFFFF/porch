# Run with:
#   porch run -f examples/hcl/variables
#   porch run -f examples/hcl/variables --var environment=production
#   porch run -f examples/hcl/variables --var 'test_packages=["./cmd/..."]'
locals {
  build_env = {
    APP_ENV = var.environment
    VERSION = "1.0.0"
  }
}

workflow "build" {
  name        = "Build (${var.environment})"
  description = "Variables, locals and dynamic command blocks"

  command {
    type         = "shell"
    name         = "Show environment"
    env          = local.build_env
    command_line = "echo \"Building $VERSION for $APP_ENV\""
  }

  command {
    type = "parallel"
    name = "Tests"

    dynamic "command" {
      for_each = var.test_packages
      content {
        type         = "shell"
        name         = "go test ${command.value}"
        command_line = "go test ${command.value}"
      }
    }
  }
}

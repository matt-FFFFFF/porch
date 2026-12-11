# Run with: porch run -f examples/hcl/simple
workflow "simple" {
  name        = "Simple HCL Workflow"
  description = "A minimal HCL workflow"

  command {
    type         = "shell"
    name         = "Hello"
    command_line = "echo 'Hello from HCL'"
  }

  command {
    type         = "shell"
    name         = "Not run"
    command_line = "echo 'this command is disabled'"
    enabled      = false
  }

  command {
    type              = "shell"
    name              = "Always runs"
    command_line      = "echo 'cleanup'"
    runs_on_condition = "always"
  }
}

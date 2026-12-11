variable "message" {
  type    = string
  default = "hello from hcl"
}

workflow "test" {
  name = "HCL Test"

  command {
    type         = "shell"
    name         = "Echo"
    command_line = "echo ${var.message}"
  }

  command {
    type         = "shell"
    name         = "Disabled"
    command_line = "exit 1"
    enabled      = false
  }
}

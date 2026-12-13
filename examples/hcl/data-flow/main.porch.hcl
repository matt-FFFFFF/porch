# Passing data between commands, and if expressions (macOS and Linux).
# Run with: porch run -f examples/hcl/data-flow
# HCL expands ${ itself, so placeholders are written $${{ ... }}.
workflow "data_flow" {
  name = "Data flow"

  command {
    type         = "shell"
    name         = "Version"
    id           = "version"
    command_line = "echo version=1.2.3 >> \"$PORCH_OUTPUT\""
  }

  command {
    type         = "shell"
    name         = "Tag"
    if           = "commands.version.outputs.version != ''"
    env          = { VERSION = "$${{ commands.version.outputs.version }}" }
    command_line = "echo tagging app:$VERSION"
  }

  command {
    type         = "shell"
    name         = "Collect logs on failure"
    if           = "failure()"
    command_line = "echo collecting logs"
  }
}

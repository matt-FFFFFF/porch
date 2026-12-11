# Run with: porch run -f examples/hcl/nested
# Each workflow becomes a serial batch. Multiple workflows run in order of their labels.
workflow "a_checks" {
  name = "Checks"

  command {
    type = "parallel"
    name = "Static analysis"

    command {
      type         = "shell"
      name         = "go vet"
      command_line = "go vet ./..."
    }

    command {
      type         = "shell"
      name         = "gofmt"
      command_line = "test -z \"$(gofmt -l ./cmd)\""
    }
  }
}

workflow "b_per_package" {
  name = "Per-package listing"

  command {
    type                       = "foreachdirectory"
    name                       = "Each internal package"
    working_directory          = "./internal"
    mode                       = "parallel"
    depth                      = 1
    working_directory_strategy = "item_relative"
    skip_on_not_exist          = true

    command {
      type         = "shell"
      name         = "List"
      command_line = "echo $ITEM"
    }
  }
}

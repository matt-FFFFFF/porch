# Run with: porch run -f examples/hcl/graph
#
# B needs A, C needs A and X, and X is independent and slow.
workflow "graph" {
  name        = "Graph example"
  description = "Commands that start as soon as their dependencies are done"

  command {
    type = "graph"
    name = "Build graph"

    command {
      type         = "shell"
      name         = "A"
      id           = "a"
      command_line = "sleep 1 && echo A"
    }

    command {
      type         = "shell"
      name         = "X (slow)"
      id           = "x"
      command_line = "sleep 3 && echo X"
    }

    command {
      type         = "shell"
      name         = "B"
      depends_on   = ["a"]
      command_line = "echo B"
    }

    command {
      type         = "shell"
      name         = "C"
      depends_on   = ["a", "x"]
      command_line = "echo C"
    }
  }
}

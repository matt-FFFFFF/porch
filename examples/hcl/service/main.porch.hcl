# A background service with a readiness check (macOS and Linux, needs python3 and curl).
# Run with: porch run -f examples/hcl/service
workflow "service" {
  name = "Service"

  command {
    type = "serial"
    name = "Test against a local server"

    command {
      type         = "service"
      name         = "Web server"
      command_line = "python3 -m http.server 18080 --bind 127.0.0.1"

      ready {
        command_line = "curl -fsS -o /dev/null http://127.0.0.1:18080/"
        interval     = "250ms"
        timeout      = "30s"
      }
    }

    command {
      type         = "shell"
      name         = "Request"
      command_line = "curl -fsS -o /dev/null http://127.0.0.1:18080/"
    }
  }

  # The server was stopped when its batch ended.
  command {
    type         = "shell"
    name         = "Server stopped"
    command_line = "! curl -fsS -o /dev/null http://127.0.0.1:18080/"
  }
}

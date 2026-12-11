variable "environment" {
  description = "Target environment"
  type        = string
  default     = "development"
}

variable "test_packages" {
  description = "Packages to test"
  type        = list(string)
  default     = ["./internal/config/...", "./internal/runbatch/..."]
}

// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package plan holds the compiled form of a porch configuration: an immutable DAG of nodes with
// stable IDs, resolved working directories and merged environments. A YAML or HCL configuration is
// compiled to a Plan, which can be printed, saved to a file and later built into runnables and run.
package plan

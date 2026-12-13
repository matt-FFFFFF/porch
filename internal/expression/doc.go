// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package expression compiles and evaluates the expressions porch accepts in a command's if field,
// and expands the ${{ ... }} placeholders allowed in env values.
//
// Expressions use the expr language (github.com/expr-lang/expr). They can read:
//
//   - env.NAME: an environment variable the command will see, "" when unset;
//   - commands.ID.outputs.NAME: an output set by an earlier command with that id, "" when unset;
//   - exists(path): whether a file or directory exists, relative to the command's working directory;
//   - success(), failure(), cancelled(), always(): the status of the run so far.
package expression

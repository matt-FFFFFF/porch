// Copyright (c) matt-FFFFFF 2025. All rights reserved.
// SPDX-License-Identifier: MIT

// Package outputpipe processes the output of a command before it is stored anywhere.
//
// Each output stream goes through the same pipeline: an AddMaskScanner registers values that a
// command asks to be masked (the ::add-mask:: directive) and removes those lines, then a Masker
// replaces every registered secret with ***, and only then is the output written to its sinks
// (the log file, the in-memory HeadTailBuffer kept in the result, and the ChunkWriter that reports
// output events). Masking before any sink means a secret never reaches a result, an event, the TUI
// or a log file.
package outputpipe

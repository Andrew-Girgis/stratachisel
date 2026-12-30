// Package noquery keeps Bubble Tea from questioning the terminal at startup.
//
// Bubble Tea v1 asks the terminal for its background color in an init function,
// which would delay every command by up to five seconds on terminals that do not
// answer, not only the TUI. Nothing here depends on the background, so the answer
// is set in advance.
//
// It works because Go initializes packages in the order of their import paths
// once their dependencies are ready: this one must not import Bubble Tea, and its
// path must sort before it. TestNoTerminalQuery in cmd checks that.
package noquery

import "github.com/charmbracelet/lipgloss"

func init() { lipgloss.SetHasDarkBackground(true) }

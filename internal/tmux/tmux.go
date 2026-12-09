// Package tmux wires the teleprompter pane into a tmux window.
package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// WindowOption names the window option that holds the strip's pane id.
// Bindings read it, so they act only in windows that have a strip.
const WindowOption = "@ctp_pane"

// Inside reports whether we run inside tmux.
func Inside() bool { return os.Getenv("TMUX") != "" }

// Pane is this process's pane id ($TMUX_PANE), "" outside tmux.
func Pane() string { return os.Getenv("TMUX_PANE") }

// Run runs tmux with args and returns trimmed stdout.
func Run(args ...string) (string, error) {
	out, err := exec.Command("tmux", args...).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("tmux %s: %s", strings.Join(args, " "), strings.TrimSpace(string(ee.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// SplitAbove opens a pane of height rows above target running argv, without
// moving the focus, and returns the new pane id.
func SplitAbove(target string, rows int, cwd string, argv []string) (string, error) {
	args := []string{"split-window", "-v", "-b", "-d", "-l", strconv.Itoa(rows), "-P", "-F", "#{pane_id}"}
	if target != "" {
		args = append(args, "-t", target)
	}
	if cwd != "" {
		args = append(args, "-c", cwd)
	}
	args = append(args, argv...)
	return Run(args...)
}

// SetWindowPane records the strip's pane id on target's window.
func SetWindowPane(target, pane string) error {
	_, err := Run("set-option", "-w", "-t", target, WindowOption, pane)
	return err
}

// UnsetWindowPane clears the record.
func UnsetWindowPane(target string) error {
	_, err := Run("set-option", "-wu", "-t", target, WindowOption)
	return err
}

// KillPane closes pane.
func KillPane(pane string) error {
	_, err := Run("kill-pane", "-t", pane)
	return err
}

// Resize sets pane's height in rows.
func Resize(pane string, rows int) error {
	_, err := Run("resize-pane", "-t", pane, "-y", strconv.Itoa(rows))
	return err
}

// WindowHeight is the height of pane's window.
func WindowHeight(pane string) int {
	out, err := Run("display-message", "-p", "-t", pane, "#{window_height}")
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(out)
	return n
}

// Binding maps a tmux key to the key the strip's TUI understands.
type Binding struct {
	Key     string // tmux key name, e.g. C-Up
	Forward string // key sent to the strip pane, e.g. k
}

// BindArgs builds the `bind-key` arguments for b: in a window with a strip it
// sends Forward to the strip pane; anywhere else the key passes through.
func BindArgs(b Binding) []string {
	send := fmt.Sprintf("run-shell -b \"tmux send-keys -t '#{%s}' %s\"", WindowOption, b.Forward)
	pass := "send-keys " + b.Key
	return []string{"bind-key", "-n", b.Key, "if-shell", "-F", "#{" + WindowOption + "}", send, pass}
}

// Bind installs bindings in the root table (idempotent: re-binding replaces).
func Bind(bs []Binding) error {
	for _, b := range bs {
		if b.Key == "" {
			continue
		}
		if _, err := Run(BindArgs(b)...); err != nil {
			return err
		}
	}
	return nil
}

// Unbind removes bindings from the root table.
func Unbind(bs []Binding) error {
	var first error
	for _, b := range bs {
		if b.Key == "" {
			continue
		}
		if _, err := Run("unbind-key", "-n", b.Key); err != nil && first == nil {
			first = err
		}
	}
	return first
}

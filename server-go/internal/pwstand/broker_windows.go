package pwstand

import (
	"errors"
	"os/exec"
)

func asUser(*exec.Cmd, string) error { return errors.New("not on Windows") }

// Serve is not offered on Windows.
func Serve(string, string, int) error { return errors.New("not on Windows") }

// Client is not offered on Windows.
func Client(string, []string, string) int { return 255 }

func hangUpOn(*exec.Cmd, <-chan struct{}, <-chan struct{}) {}

func forward(string, []string, string, Stdio) int { return 255 }

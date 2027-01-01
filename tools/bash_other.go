//go:build !unix

package tools

import "os/exec"

func configureCancel(*exec.Cmd) {}

//go:build !windows

package senpai

import (
	"os/exec"
	"runtime"
	"strings"
)

func openLink(link string) {
	if strings.HasPrefix(link, "-") {
		// Avoid injection of parameters.
		// Sadly xdg-open does not support "--"...
		return
	}
	cmdName := "xdg-open"
	if runtime.GOOS == "darwin" {
		cmdName = "open"
	}
	exec.Command(cmdName, link).Run()
}

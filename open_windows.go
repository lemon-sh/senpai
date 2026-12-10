//go:build windows

package senpai

import (
	"golang.org/x/sys/windows"
)

func openLink(link string) {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return
	}
	file, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return
	}
	windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}

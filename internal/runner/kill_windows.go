package runner

import (
	"os/exec"
	"strconv"
)

func ownGroup(cmd *exec.Cmd) {
	cmd.Cancel = func() error { killGroup(cmd); return nil }
}

func killGroup(cmd *exec.Cmd) {
	exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
}

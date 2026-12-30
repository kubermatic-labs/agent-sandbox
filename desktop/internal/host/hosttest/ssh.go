package hosttest

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// SSH returns a folder with an ssh that leads to this host, whatever its name.
func (h Host) SSH(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(h.Dir, "ssh")
	h.program(t, filepath.Join(dir, "ssh"), "ssh")
	return dir
}

// required are what every connection must turn off.
var required = []string{"ForwardAgent=no", "ForwardX11=no", "ClearAllForwardings=yes", "PermitLocalCommand=no", "RemoteCommand=none"}

func (h Host) ssh(args []string) int {
	var options []string
	var socket, action, tty string
	noCommand := false
	i := 0
	for ; i < len(args) && args[i] != "--"; i++ {
		switch args[i] {
		case "-o":
			i++
			options = append(options, args[i])
			if v, ok := strings.CutPrefix(args[i], "ControlPath="); ok {
				socket = strings.Trim(v, `"`)
			}
		case "-O":
			i++
			action = args[i]
		case "-p", "-i", "-F":
			i++
		case "-N":
			noCommand = true
		case "-T", "-tt":
			tty = args[i]
		}
	}
	say := func(code int, s string) int {
		_, _ = fmt.Fprintln(os.Stderr, s)
		return code
	}
	for _, o := range required {
		if !slices.Contains(options, o) {
			return say(99, "missing "+o)
		}
	}
	if i+1 >= len(args) {
		return say(99, "no -- before the host")
	}
	name, command := args[i+1], strings.Join(args[i+2:], " ")
	_, err := os.Stat(socket)
	net, _ := h.read("net")
	connected := err == nil && net != "refused"
	switch {
	case action == "check" && connected:
		return 0
	case action == "exit" && connected:
		h.log("disconnect")
		return map[bool]int{true: 0, false: 1}[os.Remove(socket) == nil]
	case action != "":
		return 255
	}
	if net == "login" && slices.Contains(options, "BatchMode=yes") && !connected {
		net = "denied"
	}
	switch net {
	case "refused":
		_ = os.Remove(socket)
		return say(255, "ssh: connect to host "+name+" port 22: Connection refused")
	case "denied":
		h.log("denied")
		return say(255, name+": Permission denied (publickey,password).")
	case "unknown":
		return say(255, "No ED25519 host key is known for "+name+" and you have requested strict checking.\r\nHost key verification failed.")
	case "changed":
		h.log("changed")
		return say(255, "@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\r\nHost key verification failed.")
	case "hang":
		time.Sleep(time.Minute)
	}
	if noCommand {
		h.log("connect")
		if err := os.WriteFile(socket, nil, 0o600); err != nil {
			return say(255, err.Error())
		}
		return 0
	}
	if !connected {
		h.log("direct %s", tty)
	}
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir = filepath.Join(h.Dir, "home")
	cmd.Env = []string{"SHELL=/bin/sh", "HOME=" + cmd.Dir, "PATH=/usr/bin:/bin", "TERM=" + os.Getenv("TERM")}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		return say(255, err.Error())
	}
	return 0
}

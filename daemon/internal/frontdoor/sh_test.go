package frontdoor

import "os/exec"

func runSh(args ...string) ([]byte, error) {
	return exec.Command("sh", args...).CombinedOutput()
}

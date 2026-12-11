package host

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const binfmtDir = "/proc/sys/fs/binfmt_misc"

// IsolateBinfmt cuts the service off from the host's binfmt_misc handlers.
//
// StartOS registers QEMU user-mode emulators host-wide, and the kernel applies them to any
// process, containers included. BuildKit would notice, advertise the emulated platforms and
// run foreign-architecture builds under QEMU, which defeats the point of a native build
// node. Since Linux 6.7 a user namespace can mount its own binfmt_misc instance, and a
// fresh one is empty; execs in this namespace then use it instead of the host's.
//
// It reports whether the service now has an empty instance of its own.
func IsolateBinfmt() bool {
	if registered() == 0 && mounted() {
		return true
	}
	if _, err := os.Stat(binfmtDir); err != nil {
		// No binfmt_misc in this kernel at all: nothing can be emulated.
		return true
	}
	if !mounted() {
		flags := uintptr(syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC)
		if err := syscall.Mount("binfmt_misc", binfmtDir, "binfmt_misc", flags, ""); err != nil {
			return false
		}
	}
	// On an older kernel the mount succeeds but shows the host's handlers.
	return registered() == 0
}

// registered counts the handlers visible at the mount point.
func registered() int {
	entries, err := os.ReadDir(binfmtDir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.Name() != "register" && e.Name() != "status" {
			n++
		}
	}
	return n
}

func mounted() bool {
	_, err := os.Stat(filepath.Join(binfmtDir, "register"))
	return err == nil
}

// IsNative reports whether platform (e.g. "linux/arm64/v8") is one this machine runs natively.
func IsNative(platform string) bool {
	for _, p := range NativePlatforms() {
		if p == platform || strings.HasPrefix(platform, p+"/") {
			return true
		}
	}
	return false
}

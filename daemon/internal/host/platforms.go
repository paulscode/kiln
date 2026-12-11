package host

import (
	"bufio"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// NativePlatforms lists the OCI platforms this machine executes without emulation.
//
// BuildKit's own detection cannot tell native from emulated: it runs a test binary per
// architecture, and that succeeds through any QEMU binfmt handler registered on the host.
// A Kiln node exists to build natively, so the list is computed here and given to BuildKit
// explicitly.
func NativePlatforms() []string {
	switch runtime.GOARCH {
	case "amd64":
		out := []string{"linux/amd64"}
		flags := cpuFlags()
		has := func(names ...string) bool {
			for _, n := range names {
				if !flags[n] {
					return false
				}
			}
			return true
		}
		// x86-64 microarchitecture levels, as defined by the psABI.
		if has("cx16", "lahf_lm", "popcnt", "sse4_1", "sse4_2", "ssse3") {
			out = append(out, "linux/amd64/v2")
			if has("avx", "avx2", "bmi1", "bmi2", "f16c", "fma", "abm", "movbe", "xsave") {
				out = append(out, "linux/amd64/v3")
				if has("avx512f", "avx512bw", "avx512cd", "avx512dq", "avx512vl") {
					out = append(out, "linux/amd64/v4")
				}
			}
		}
		// 32-bit x86 runs natively when the kernel has IA-32 emulation, which exposes this file.
		if _, err := os.Stat("/proc/sys/abi/vsyscall32"); err == nil {
			out = append(out, "linux/386")
		}
		return out
	case "arm64":
		out := []string{"linux/arm64"}
		// Many, but not all, 64-bit Arm cores can also run 32-bit code (a Raspberry Pi can; the
		// newest server and workstation cores cannot). Ask the kernel.
		if compat32() {
			out = append(out, "linux/arm/v7", "linux/arm/v6")
		}
		return out
	}
	return []string{"linux/" + runtime.GOARCH}
}

func cpuFlags() map[string]bool {
	out := map[string]bool{}
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok || strings.TrimSpace(k) != "flags" {
			continue
		}
		for _, flag := range strings.Fields(v) {
			out[flag] = true
		}
		break
	}
	return out
}

// compat32 reports whether the kernel accepts the 32-bit personality, which on arm64 it
// only does when the CPUs can run AArch32 user code. The check changes the calling
// process's personality, so it runs in a throwaway child (see ProbeCompat32).
func compat32() bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	return exec.Command(self, "probe-compat32").Run() == nil
}

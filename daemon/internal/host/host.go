// Package host reads facts and live metrics about the machine from /proc. Inside a StartOS
// service container these files show the whole host, which is what Kiln wants: the limits
// it applies to builds are decided by what the rest of the server is doing.
package host

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// Arch returns the StartOS name for the CPU architecture.
func Arch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "riscv64":
		return "riscv64"
	}
	return runtime.GOARCH
}

// Platform returns the OCI platform string for this machine, e.g. linux/arm64.
func Platform() string { return "linux/" + runtime.GOARCH }

// CPUs returns the number of logical CPUs.
func CPUs() int { return runtime.NumCPU() }

// Kernel returns the running kernel release.
func Kernel() string {
	var u syscall.Utsname
	if err := syscall.Uname(&u); err != nil {
		return ""
	}
	b := make([]byte, 0, len(u.Release))
	for _, c := range u.Release {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b)
}

// CPUModel returns a human-readable CPU name, best effort.
func CPUModel() string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	defer f.Close()
	var implementer, part, hardware, isa, uarch string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "model name", "Model Name":
			if v != "" {
				return v
			}
		case "Hardware", "Model":
			hardware = v
		case "CPU implementer":
			implementer = v
		case "CPU part":
			part = v
		case "uarch":
			uarch = v
		case "isa":
			isa = v
		}
	}
	if hardware != "" {
		return hardware
	}
	if uarch != "" {
		return uarch
	}
	if implementer != "" {
		name := armImplementers[strings.ToLower(implementer)]
		if name == "" {
			name = "Arm"
		}
		if part != "" {
			return name + " (part " + part + ")"
		}
		return name
	}
	if isa != "" {
		return "RISC-V " + isa
	}
	return ""
}

var armImplementers = map[string]string{
	"0x41": "Arm", "0x42": "Broadcom", "0x43": "Cavium", "0x4e": "NVIDIA", "0x51": "Qualcomm",
	"0x53": "Samsung", "0x61": "Apple", "0xc0": "Ampere",
}

// Memory reports MemTotal and MemAvailable in bytes.
func Memory() (total, available int64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		var dst *int64
		switch {
		case strings.HasPrefix(line, "MemTotal:"):
			dst = &total
		case strings.HasPrefix(line, "MemAvailable:"):
			dst = &available
		default:
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
				*dst = kb * 1024
			}
		}
		if total != 0 && available != 0 {
			break
		}
	}
	return total, available
}

// CPUTimes is a snapshot of the aggregate "cpu" line of /proc/stat, in clock ticks.
type CPUTimes struct {
	Total uint64
	Idle  uint64
}

// ReadCPUTimes reads the host-wide CPU counters.
func ReadCPUTimes() (CPUTimes, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return CPUTimes{}, false
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return CPUTimes{}, false
	}
	var t CPUTimes
	for i, f := range fields[1:] {
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			continue
		}
		// guest (index 8) and guest_nice (9) are already counted in user and nice.
		if i < 8 {
			t.Total += v
		}
		// idle (3) and iowait (4)
		if i == 3 || i == 4 {
			t.Idle += v
		}
	}
	return t, true
}

// Usage returns the fraction of all CPUs busy between two snapshots, 0..1.
func Usage(prev, cur CPUTimes) float64 {
	dt := float64(cur.Total - prev.Total)
	if dt <= 0 {
		return 0
	}
	busy := dt - float64(cur.Idle-prev.Idle)
	if busy < 0 {
		return 0
	}
	if busy > dt {
		return 1
	}
	return busy / dt
}

// Disk reports the totals of the filesystem containing path.
func Disk(path string) (total, free int64, fsType string, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, "", err
	}
	bs := int64(st.Bsize)
	return int64(st.Blocks) * bs, int64(st.Bavail) * bs, fsName(int64(st.Type)), nil
}

func fsName(magic int64) string {
	switch uint32(magic) {
	case 0x9123683E:
		return "btrfs"
	case 0xEF53:
		return "ext4"
	case 0x58465342:
		return "xfs"
	case 0x794C7630:
		return "overlay"
	case 0x01021994:
		return "tmpfs"
	case 0x2FC12FC1:
		return "zfs"
	case 0xF2F52010:
		return "f2fs"
	case 0x65735546:
		return "fuse"
	}
	return "unknown"
}

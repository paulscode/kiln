package host

import "syscall"

const perLinux32 = 0x0008

// ProbeCompat32 is the body of `kilnd probe-compat32`: it exits 0 when the kernel accepts
// the 32-bit personality.
func ProbeCompat32() bool {
	_, _, errno := syscall.Syscall(syscall.SYS_PERSONALITY, perLinux32, 0, 0)
	return errno == 0
}

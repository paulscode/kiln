// Package runcshim is what BuildKit runs in place of runc ("kiln-runc" is a link to kilnd).
//
// For the commands that start a container (run, create, exec) it does two things and then
// becomes the real runc:
//
//   - It removes CAP_NET_RAW from the container's process. Build steps share one bridge;
//     with raw sockets a step could forge ARP and IP traffic to intercept or tamper with
//     another build's network connections. (Podman drops it by default too. The cost:
//     ping does not work in a build step.)
//   - It moves itself into Kiln's "builds/runc" cgroup. runc (in a user namespace, with no
//     cgroup path in the spec) creates each build container's cgroup as a sibling of its
//     own, so every build step lands under ".../kiln/builds/", where kilnd applies the CPU
//     and memory caps and the freezer. If that cgroup is not there (limits unavailable),
//     the move is skipped and the build runs ungoverned.
//
// Every other command (kill, delete, state, ...) is passed straight through, and stays
// where it is: while builds are frozen, a runc inside the frozen cgroup could not cancel
// or clean up a build.
package runcshim

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Name is the file name BuildKit invokes the shim by.
const Name = "kiln-runc"

const dropped = "CAP_NET_RAW"

// Main runs the shim with os.Args and never returns.
func Main() {
	args := os.Args[1:]
	cmd, rest := subcommand(args)
	switch cmd {
	case "run", "create":
		if err := editSpec(filepath.Join(flagValue(rest, "--bundle", "-b", "."), "config.json"), true); err != nil {
			fail(err)
		}
		joinCgroup()
	case "exec":
		if p := flagValue(rest, "--process", "-p", ""); p != "" {
			if err := editSpec(p, false); err != nil {
				fail(err)
			}
		} else if hasFlag(rest, "--cap", "-c") {
			fail(errors.New("exec --cap is not allowed"))
		}
		joinCgroup()
	}
	runc := os.Getenv("KILN_RUNC")
	if runc == "" {
		runc = "buildkit-runc"
	}
	path, err := exec.LookPath(runc)
	if err != nil {
		fail(err)
	}
	fail(syscall.Exec(path, append([]string{runc}, args...), os.Environ()))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "kiln-runc:", err)
	os.Exit(1)
}

// subcommand finds runc's subcommand: the first argument that is not a global flag. The
// only global flags BuildKit passes with a separate value are --log, --log-format, --root,
// --criu and --rootless.
func subcommand(args []string) (string, []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--log" || a == "--log-format" || a == "--root" || a == "--criu" || a == "--rootless":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return a, args[i+1:]
		}
	}
	return "", nil
}

// flagValue returns a subcommand flag's value, in any of runc's spellings.
func flagValue(args []string, long, short, def string) string {
	for i, a := range args {
		for _, name := range []string{long, short, "-" + long} {
			if a == name && i+1 < len(args) {
				return args[i+1]
			}
			if v, ok := strings.CutPrefix(a, name+"="); ok {
				return v
			}
		}
	}
	return def
}

func hasFlag(args []string, long, short string) bool {
	for _, a := range args {
		if a == long || a == short || strings.HasPrefix(a, long+"=") || strings.HasPrefix(a, short+"=") {
			return true
		}
	}
	return false
}

// editSpec removes the dropped capability from a container spec (config.json, where the
// process is under "process") or from an exec's process file.
func editSpec(path string, bundle bool) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, err := dropCap(b, bundle)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if out == nil {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp := path + ".kiln"
	if err := os.WriteFile(tmp, out, st.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// dropCap returns the edited JSON, or nil if there was nothing to change.
func dropCap(b []byte, bundle bool) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // keep ids and limits exactly as written
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	proc := doc
	if bundle {
		p, ok := doc["process"].(map[string]any)
		if !ok {
			return nil, nil
		}
		proc = p
	}
	caps, ok := proc["capabilities"].(map[string]any)
	if !ok {
		return nil, nil
	}
	changed := false
	for set, v := range caps {
		list, ok := v.([]any)
		if !ok {
			continue
		}
		kept := list[:0:0]
		for _, c := range list {
			if s, _ := c.(string); strings.EqualFold(s, dropped) {
				changed = true
				continue
			}
			kept = append(kept, c)
		}
		caps[set] = kept
	}
	if !changed {
		return nil, nil
	}
	return json.Marshal(doc)
}

func joinCgroup() {
	cg := os.Getenv("KILN_BUILDS_CGROUP")
	if cg == "" {
		cg = "/sys/fs/cgroup/kiln/builds"
	}
	_ = os.WriteFile(filepath.Join(cg, "runc", "cgroup.procs"), []byte(strconv.Itoa(os.Getpid())), 0)
}

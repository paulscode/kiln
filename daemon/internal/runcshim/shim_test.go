package runcshim

import (
	"strings"
	"testing"
)

func TestDropCapFromBundleAndProcess(t *testing.T) {
	spec := `{"ociVersion":"1.2.0","process":{"user":{"uid":4294967294},"capabilities":{"bounding":["CAP_CHOWN","CAP_NET_RAW"],"effective":["CAP_NET_RAW"],"permitted":["CAP_CHOWN","CAP_NET_RAW"]}},"linux":{"resources":{"memory":{"limit":9223372036854775807}}}}`
	out, err := dropCap([]byte(spec), true)
	if err != nil || out == nil {
		t.Fatalf("out=%s err=%v", out, err)
	}
	s := string(out)
	if strings.Contains(s, "NET_RAW") || !strings.Contains(s, "CAP_CHOWN") {
		t.Fatalf("caps not edited: %s", s)
	}
	if !strings.Contains(s, "4294967294") || !strings.Contains(s, "9223372036854775807") {
		t.Fatalf("numbers changed: %s", s)
	}
	proc := `{"args":["sh"],"capabilities":{"bounding":["cap_net_raw"]}}`
	out, err = dropCap([]byte(proc), false)
	if err != nil || strings.Contains(strings.ToUpper(string(out)), "NET_RAW") {
		t.Fatalf("process file not edited: %s %v", out, err)
	}
	if out, _ := dropCap([]byte(`{"process":{"capabilities":{"bounding":["CAP_CHOWN"]}}}`), true); out != nil {
		t.Fatal("rewrote a spec with nothing to change")
	}
}

func TestArgParsing(t *testing.T) {
	cmd, rest := subcommand([]string{"--root", "/r", "--log", "/l", "--log-format", "json", "--systemd-cgroup", "create", "--bundle", "/b", "id"})
	if cmd != "create" || flagValue(rest, "--bundle", "-b", ".") != "/b" {
		t.Fatalf("cmd=%q rest=%v", cmd, rest)
	}
	_, rest = subcommand([]string{"exec", "--process=/p.json", "--detach", "id"})
	if flagValue(rest, "--process", "-p", "") != "/p.json" {
		t.Fatal("--process= not found")
	}
	_, rest = subcommand([]string{"run", "-b", "/x", "id"})
	if flagValue(rest, "--bundle", "-b", ".") != "/x" {
		t.Fatal("-b not found")
	}
}

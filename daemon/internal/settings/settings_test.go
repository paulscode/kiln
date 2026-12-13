package settings

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paulscode/kiln/daemon/internal/model"
)

func TestDefaultsAreValidAndSurviveReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, dir, "my-server.local")
	if err != nil {
		t.Fatal(err)
	}
	cur := s.Get()
	if cur.NodeName != "my-server" {
		t.Errorf("node name = %q", cur.NodeName)
	}
	if err := validate(&cur); err != nil {
		t.Fatalf("defaults do not validate: %v", err)
	}
	if cur.GC.ReservedBytes > cur.GC.MaxUsedBytes || cur.DiskGuard.MinFreeBytes <= 0 || cur.Limits.MemoryReserveBytes <= 0 {
		t.Errorf("implausible defaults: %+v", cur)
	}
	id := s.State().NodeID
	if len(id) != 6 {
		t.Fatalf("node id = %q", id)
	}
	again, _ := Open(dir, dir, "renamed")
	if again.State().NodeID != id || again.Get().NodeName != "my-server" {
		t.Error("reopening did not keep the node id and name")
	}
}

func TestUpdateIsADeepPartialMerge(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir, dir, "n")
	before := s.Get()
	var seenOld, seenNew model.Settings
	s.OnChange(func(o, n model.Settings) { seenOld, seenNew = o, n })
	_, cur, err := s.Update([]byte(`{"limits":{"cpuPercent":40},"network":{"mode":"lan"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if cur.Limits.CPUPercent != 40 || cur.Network.Mode != "lan" {
		t.Errorf("update not applied: %+v", cur)
	}
	if cur.Limits.MemoryMode != before.Limits.MemoryMode || cur.Limits.MemoryReserveBytes != before.Limits.MemoryReserveBytes || cur.GC != before.GC {
		t.Error("fields that were not sent changed")
	}
	if seenOld.Limits.CPUPercent != before.Limits.CPUPercent || seenNew.Limits.CPUPercent != 40 {
		t.Error("the change callback did not see old and new")
	}
}

func TestUpdateRejectsInvalidValuesAndKeepsTheOld(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir, dir, "n")
	before := s.Get()
	for _, bad := range []string{
		`{"limits":{"cpuPercent":0}}`, `{"limits":{"cpuPercent":101}}`, `{"limits":{"memoryMode":"lots"}}`,
		`{"limits":{"memoryMode":"fixed","memoryBytes":1024}}`, `{"network":{"mode":"open"}}`,
		`{"gc":{"maxUsedBytes":5}}`, `{"history":{"maxBuilds":1}}`, `{"clientCertDays":0}`, `not json`,
		`{"notifications":[{"type":"smoke","url":"https://x"}]}`, `{"notifications":[{"type":"ntfy","url":"ftp://x"}]}`,
		`{"notifications":[{"type":"ntfy","url":"https://x","events":["nope"]}]}`,
	} {
		if _, _, err := s.Update([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if got := s.Get(); got.Limits != before.Limits || got.Network != before.Network {
		t.Error("a rejected update changed the settings")
	}
}

func TestNotificationSecretsAreWriteOnly(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir, dir, "n")
	_, cur, err := s.Update([]byte(`{"notifications":[{"name":"hook","type":"webhook","url":"https://example.com/h","enabled":true,"events":["build.failed"],"secret":"s3cret"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := cur.Notifications[0].ID
	pub := s.Public()
	if pub.Notifications[0].Secret != "" || !pub.Notifications[0].HasSecret {
		t.Fatalf("the public view leaks or loses the secret: %+v", pub.Notifications[0])
	}
	// The dashboard sends the target back without the secret: it must be kept.
	if _, _, err := s.Update([]byte(`{"notifications":[{"id":"` + id + `","name":"renamed","type":"webhook","url":"https://example.com/h","enabled":true,"events":["build.failed"],"hasSecret":true}]}`)); err != nil {
		t.Fatal(err)
	}
	if got := s.Get().Notifications[0]; got.Secret != "s3cret" || got.Name != "renamed" {
		t.Fatalf("the secret was not preserved: %+v", got)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	if st, _ := os.Stat(filepath.Join(dir, "settings.json")); st.Mode().Perm() != 0o600 {
		t.Errorf("settings.json is readable by others: %v (%d bytes)", st.Mode(), len(raw))
	}
}

func TestCorruptSettingsFallBackToDefaults(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{ this is not json"), 0o600)
	s, err := Open(dir, dir, "n")
	if err != nil {
		t.Fatalf("a corrupt settings file stopped the daemon: %v", err)
	}
	if s.Get().Limits.CPUPercent != 75 {
		t.Error("defaults were not used")
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "settings.json.invalid")); err != nil || string(raw) != "{ this is not json" {
		t.Errorf("the unusable file was not kept as it was: %q %v", raw, err)
	}
}

func TestRemovingATargetDoesNotMoveItsSecretToAnother(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir, dir, "n")
	_, cur, err := s.Update([]byte(`{"notifications":[
		{"name":"private","type":"ntfy","url":"https://ntfy.home.example/t","enabled":true,"events":["build.failed"],"token":"private-token"},
		{"name":"public","type":"ntfy","url":"https://ntfy.sh/t","enabled":true,"events":["build.failed"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	pub := cur.Notifications[1]
	// The dashboard removes the first target and sends the rest back, secrets omitted.
	if _, _, err := s.Update([]byte(`{"notifications":[{"id":"` + pub.ID + `","name":"public","type":"ntfy","url":"https://ntfy.sh/t","enabled":true,"events":["build.failed"],"hasToken":false}]}`)); err != nil {
		t.Fatal(err)
	}
	got := s.Get().Notifications
	if len(got) != 1 || got[0].Token != "" {
		t.Fatalf("the removed target's token moved to the remaining one: %+v", got)
	}
}

func TestASecretDoesNotFollowATargetToANewURL(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir, dir, "n")
	_, cur, err := s.Update([]byte(`{"notifications":[{"name":"mine","type":"ntfy","url":"https://ntfy.home.example/t","enabled":true,"events":["build.failed"],"token":"private-token"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := cur.Notifications[0].ID
	if _, _, err := s.Update([]byte(`{"notifications":[{"id":"` + id + `","name":"mine","type":"ntfy","url":"https://ntfy.sh/t","enabled":true,"events":["build.failed"],"hasToken":true}]}`)); err != nil {
		t.Fatal(err)
	}
	if got := s.Get().Notifications[0]; got.Token != "" {
		t.Fatalf("the token followed the target to a new URL: %+v", got)
	}
}

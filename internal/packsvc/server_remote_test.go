package packsvc

import "testing"

func TestRemoteSettingsKeepLaunchSettingsAndDropPinOnNewHost(t *testing.T) {
	s := &Service{Profiles: &fakeProfiles{dir: t.TempDir()}}
	if err := s.SetServerSetting("valheim-server", "srv", "world", "Mine"); err != nil {
		t.Fatal(err)
	}
	in := RemoteInput{Host: "a.example", Port: 22, Protocol: "sftp", Username: "u", Path: "/srv"}
	if err := s.SetRemoteSettings("valheim-server", "srv", in); err != nil {
		t.Fatal(err)
	}
	if err := s.TrustRemote("valheim-server", "srv", "SHA256:x"); err != nil {
		t.Fatal(err)
	}
	if f, _ := s.RemoteSettings("valheim-server", "srv"); !f.Pinned || f.Host != "a.example" {
		t.Fatalf("form = %+v", f)
	}
	in.Host = "b.example"
	if err := s.SetRemoteSettings("valheim-server", "srv", in); err != nil {
		t.Fatal(err)
	}
	if f, _ := s.RemoteSettings("valheim-server", "srv"); f.Pinned {
		t.Fatal("pin survived a host change")
	}
	form, _ := s.ServerSettings("valheim-server", "srv")
	for _, set := range form.Settings {
		if set.ID == "world" && set.Value != "Mine" {
			t.Fatalf("launch setting lost: %+v", set)
		}
	}
	if err := s.SetRemoteSettings("valheim-server", "srv", RemoteInput{Port: 22, Protocol: "http"}); err == nil {
		t.Fatal("bad protocol accepted")
	}
}

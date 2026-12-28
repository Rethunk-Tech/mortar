package sharesvc

import (
	"bytes"
	"encoding/base64"
	"slices"
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/share"
	"github.com/Rethunk-Tech/mortar/internal/testenv"
)

func TestMissingNamesWhatDidNotArriveAndWhatNeverLeft(t *testing.T) {
	s, _ := newService(t, true)
	p := testenv.Profile(t, s.d.Profiles, "stardew", "P")
	sender := profile.Profile{Name: "Desk", Entries: []profile.Entry{
		{Key: "nexus-7-8", Source: profile.Source{Kind: profile.KindNexus, ModID: 7, FileID: 8, ModName: "Sent"}},
		{Key: "nexus-9-0", Source: profile.Source{Kind: profile.KindNexus, ModID: 9, ModName: "Stayed"}},
	}}
	var buf bytes.Buffer
	if _, err := share.Write(&buf, "stardew", sender, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Missing("stardew", p.ID, base64.RawStdEncoding.EncodeToString(buf.Bytes()))
	if err != nil || !slices.Equal(got.Missing, []string{"Sent"}) || len(got.LeftOut) != 1 {
		t.Fatalf("reconciled = %+v, %v", got, err)
	}
}

package share

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/Rethunk-Tech/go-safefs"
	"github.com/andybalholm/brotli"

	"github.com/Rethunk-Tech/mortar/internal/profile"
)

func TestShareMetadata(t *testing.T) {
	const pic = "https://staticdelivery.nexusmods.com/mods/1303/images/1/1.png"
	p := profile.Profile{Name: "Farm", Entries: []profile.Entry{{
		Key:    "k",
		Source: profile.Source{Kind: profile.KindNexus, ModID: 1, FileID: 2, ModName: "Lookup", Version: "1.2.3", Picture: pic},
	}}}
	res, err := Encode("stardew", p, profile.ShareFacts{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Parse(res.Web)
	if err != nil {
		t.Fatal(err)
	}
	if r := got.Entries[0]; r.Title != "Lookup" || r.Label != "1.2.3" || r.Picture != pic {
		t.Fatalf("metadata = %q %q %q", r.Title, r.Label, r.Picture)
	}

	// The reader before metadata: an array of 5 or 6, each entry an object whose unknown keys are ignored.
	packed, err := base64.RawURLEncoding.DecodeString(res.Payload)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := safefs.ReadCapped(brotli.NewReader(bytes.NewReader(packed)), MaxDecoded)
	if err != nil {
		t.Fatal(err)
	}
	var doc []json.RawMessage
	var old []struct {
		Source string `json:"s"`
		Mod    int    `json:"mod"`
		File   int    `json:"file"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc) < 5 || len(doc) > 6 {
		t.Fatalf("shape %d %v", len(doc), err)
	}
	if err := json.Unmarshal(doc[4], &old); err != nil || old[0].Mod != 1 || old[0].File != 2 {
		t.Fatalf("old reader: %+v %v", old, err)
	}

	for _, bad := range []Ref{
		{ModID: 1, FileID: 2, Title: strings.Repeat("a", maxTitle+1), Label: "1\u202e", Picture: "https://evil.example/a.png"},
		{ModID: 1, FileID: 2, Title: "a\nb", Picture: "http://staticdelivery.nexusmods.com/a.png"},
		{ModID: 1, FileID: 2, Picture: "https://gcdn.thunderstore.io/a.png"},
	} {
		cleanMeta(&bad)
		if bad.Title != "" || bad.Label != "" || bad.Picture != "" {
			t.Errorf("kept %+v", bad)
		}
	}
}

func TestShareMetadataLeavesALongLinkFirst(t *testing.T) {
	p := profile.Profile{Name: "Farm"}
	for i := 1; i <= 150; i++ {
		sum := sha256.Sum256([]byte{byte(i)})
		p.Entries = append(p.Entries, profile.Entry{Key: strconv.Itoa(i), Source: profile.Source{
			Kind: profile.KindNexus, ModID: i, FileID: i,
			ModName: hex.EncodeToString(sum[:]), Picture: "https://staticdelivery.nexusmods.com/" + hex.EncodeToString(sum[:]) + ".png",
		}})
	}
	res, err := Encode("stardew", p, profile.ShareFacts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Web) > DiscordLimit || res.Shared.Entries[0].Title != "" {
		t.Fatalf("link is %d long, title %q", len(res.Web), res.Shared.Entries[0].Title)
	}
}

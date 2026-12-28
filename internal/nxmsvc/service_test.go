package nxmsvc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	gocurseforge "github.com/Rethunk-Tech/go-curseforge"

	"github.com/Rethunk-Tech/go-nexusmods"
	"github.com/Rethunk-Tech/go-vintagestory/moddb"

	"github.com/Rethunk-Tech/mortar/internal/testenv/testfs"

	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/nxm"
	"github.com/Rethunk-Tech/mortar/internal/settings"
	"github.com/Rethunk-Tech/mortar/internal/source"
	"github.com/Rethunk-Tech/mortar/internal/source/curseforge"
	"github.com/Rethunk-Tech/mortar/internal/source/vsmoddb"
)

type fakeHandler struct {
	owner     nxm.Owner
	owners    map[string]nxm.Owner
	ownerErrs map[string]error
	registry  []string
	failNext  bool
}

func (f *fakeHandler) Owner(scheme string) (nxm.Owner, error) {
	if err, ok := f.ownerErrs[scheme]; ok {
		return nxm.Owner{}, err
	}
	if o, ok := f.owners[scheme]; ok {
		return o, nil
	}
	return f.owner, nil
}

func (f *fakeHandler) RegisterSchemes([]string) error { return f.Register() }

func (f *fakeHandler) Register() error {
	if f.failNext {
		return errors.New("boom")
	}
	f.owner = nxm.Owner{ID: "tech.rethunk.Mortar.desktop", Name: "Mortar", Mine: true}
	f.registry = append(f.registry, "register")
	return nil
}

func (f *fakeHandler) RegisterLinks() error {
	f.registry = append(f.registry, "links")
	return nil
}

func (f *fakeHandler) Restore(previous map[string]string) error {
	f.owner = nxm.Owner{ID: previous["nxm"], Name: previous["nxm"], Mine: false}
	f.registry = append(f.registry, "restore:"+previous["nxm"])
	return nil
}

func (f *fakeHandler) Release(schemes []string, _ map[string]string) error {
	f.registry = append(f.registry, "release:"+strings.Join(schemes, ","))
	return nil
}

func (f *fakeHandler) ForwardOther(link, previous string) error {
	f.registry = append(f.registry, "forward:"+previous+":"+link)
	return nil
}

func newService(t *testing.T, h *fakeHandler) *Service {
	t.Helper()
	testfs.DataHome(t)
	store, err := settings.Open()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(v *settings.Settings) { v.NexusUserID = 42 }); err != nil {
		t.Fatal(err)
	}
	s := NewService(store, h)
	s.now = func() time.Time { return time.Unix(1_000_000, 0) }
	return s
}

func TestListOwnersMarksMortarAndLeavesAFailedSchemeAsARow(t *testing.T) {
	h := &fakeHandler{
		owners: map[string]nxm.Owner{
			"nxm":    {ID: "tech.rethunk.Mortar.desktop", Name: "Mortar", Mine: true},
			"ror2mm": {ID: "r2modman.desktop", Name: "r2modman"},
		},
		ownerErrs: map[string]error{"mortar": errors.New("no desktop database")},
	}
	s := newService(t, h)
	got := s.ListOwners()
	byScheme := map[string]LinkOwner{}
	for _, row := range got {
		byScheme[row.Scheme] = row
	}
	if row := byScheme["nxm"]; !row.Mine || row.Name != "Mortar" {
		t.Fatalf("nxm: %+v", row)
	}
	if row := byScheme["ror2mm"]; row.Mine || row.Name != "r2modman" {
		t.Fatalf("ror2mm: %+v", row)
	}
	if row := byScheme["mortar"]; row.Name != "no desktop database" || row.Mine {
		t.Fatalf("mortar error row: %+v", row)
	}
	if _, ok := byScheme["vintagestorymodinstall"]; !ok {
		t.Fatalf("missing vsmoddb scheme in %+v", got)
	}
}

func TestEnableRecordsPreviousOwnerAndDisableRestoresIt(t *testing.T) {
	h := &fakeHandler{owner: nxm.Owner{ID: "vortex.desktop", Name: "Vortex"}}
	s := newService(t, h)
	if name, err := s.Owner(); err != nil || name != "Vortex" {
		t.Fatalf("owner %q, %v", name, err)
	}
	if err := s.Enable(); err != nil {
		t.Fatal(err)
	}
	if got := s.store.Get(); !got.NxmHandled || got.NxmPreviousHandlers["nxm"] != "vortex.desktop" || got.NxmPreviousName != "Vortex" || !got.NxmAsked {
		t.Fatalf("settings after Enable: %+v", got)
	}
	if name, _ := s.Owner(); name != "" {
		t.Errorf("Owner names %q once Mortar owns the scheme", name)
	}
	if err := s.Enable(); err != nil || s.store.Get().NxmPreviousHandlers["nxm"] != "vortex.desktop" {
		t.Fatalf("a second Enable lost the previous owner: %+v, %v", s.store.Get(), err)
	}
	if err := s.Disable(); err != nil {
		t.Fatal(err)
	}
	if got := s.store.Get(); got.NxmHandled || len(got.NxmPreviousHandlers) != 0 || h.owner.ID != "vortex.desktop" {
		t.Fatalf("after Disable: %+v, owner %+v", got, h.owner)
	}
}

func TestReleaseLinksRestoresTheRecordedHandler(t *testing.T) {
	h := &fakeHandler{owner: nxm.Owner{ID: "vortex.desktop", Name: "Vortex"}}
	s := newService(t, h)
	if err := s.Enable(); err != nil {
		t.Fatal(err)
	}
	if err := ReleaseLinks(s.store, h); err != nil {
		t.Fatal(err)
	}
	if got := s.store.Get(); got.NxmHandled || len(got.NxmPreviousHandlers) != 0 || h.owner.ID != "vortex.desktop" {
		t.Fatalf("after ReleaseLinks: %+v, owner %+v", got, h.owner)
	}
	if len(h.registry) < 2 || h.registry[len(h.registry)-1] != "restore:vortex.desktop" {
		t.Fatalf("registry calls %q", h.registry)
	}
}

func TestReleaseLinksRemovesTheKeyWhenNoneWasRecorded(t *testing.T) {
	h := &fakeHandler{}
	s := newService(t, h)
	if err := s.Enable(); err != nil {
		t.Fatal(err)
	}
	if err := ReleaseLinks(s.store, h); err != nil {
		t.Fatal(err)
	}
	if h.owner.ID != "" || s.store.Get().NxmHandled {
		t.Fatalf("after ReleaseLinks with no previous: owner %+v, settings %+v", h.owner, s.store.Get())
	}
	if h.registry[len(h.registry)-1] != "restore:" {
		t.Fatalf("registry calls %q", h.registry)
	}
}

func TestFailedRegisterChangesNothing(t *testing.T) {
	h := &fakeHandler{failNext: true}
	s := newService(t, h)
	if err := s.Enable(); err == nil || s.store.Get().NxmHandled {
		t.Fatalf("err %v, settings %+v", err, s.store.Get())
	}
}

func TestReceiveForwardsOtherGameLinks(t *testing.T) {
	h := &fakeHandler{}
	s := newService(t, h)
	if _, err := s.store.Update(func(v *settings.Settings) {
		v.NxmPreviousHandlers = map[string]string{"nxm": "vortex.desktop"}
		on := true
		v.NxmRedirectOtherGames = &on
	}); err != nil {
		t.Fatal(err)
	}
	link := "nxm://oblivion/mods/5/files/9?key=k&expires=1000600&user_id=42"
	if !s.Receive([]string{link}) {
		t.Fatal("expected nxm link")
	}
	if len(s.Inbox().Rejections) != 0 || len(s.Inbox().Arrivals) != 0 {
		t.Fatalf("other-game link should forward, not inbox: %+v", s.Inbox())
	}
	if len(h.registry) != 1 || h.registry[0] != "forward:vortex.desktop:"+link {
		t.Fatalf("registry %q", h.registry)
	}
}

func TestReceiveQueuesAcceptedAndReportsRefused(t *testing.T) {
	s := newService(t, &fakeHandler{})
	good := "nxm://stardewvalley/mods/5/files/9?key=k&expires=1000600&user_id=42"
	bad := "nxm://stardewvalley/mods/5/files/9?key=k&expires=1000600&user_id=1"
	if !s.Receive([]string{"--flag", good, bad}) || s.Receive([]string{"mortar://x"}) {
		t.Fatal("Receive misreported whether a link was present")
	}
	in := s.Inbox()
	if len(in.Arrivals) != 1 || in.Arrivals[0].Link.ModID != 5 || len(in.Rejections) != 1 || in.Rejections[0].Reason != nexusmods.ReasonUser {
		t.Fatalf("inbox %+v", in)
	}
	if again := s.Inbox(); len(again.Rejections) != 0 || len(again.Arrivals) != 1 {
		t.Fatalf("refusals are handed over once: %+v", again)
	}
	if err := s.Assign(in.Arrivals[0].ID, "stardew", "p1"); err != nil {
		t.Fatal(err)
	}
	got := <-s.Assigned
	if got.Profile != "p1" || got.Link.FileID != 9 {
		t.Fatalf("assigned %+v", got)
	}
	if err := s.Assign(in.Arrivals[0].ID, "stardew", "p1"); err == nil {
		t.Error("a link was assigned twice")
	}
	if len(s.Inbox().Arrivals) != 0 {
		t.Error("assigned arrival still waiting")
	}
}

func TestIgnoreDropsTheArrival(t *testing.T) {
	s := newService(t, &fakeHandler{})
	link := "nxm://stardewvalley/mods/5/files/9?key=k&expires=1000600&user_id=42"
	s.Receive([]string{link})
	s.Ignore(s.Inbox().Arrivals[0].ID)
	if len(s.Inbox().Arrivals) != 0 || len(s.Assigned) != 0 {
		t.Error("ignored link survived")
	}
	s.Receive([]string{link})
	if len(s.Inbox().Arrivals) != 1 {
		t.Error("ignored link was not accepted when it arrived again")
	}
}

func TestReceiveRoutesALinkTheQueueWaitsFor(t *testing.T) {
	s := newService(t, &fakeHandler{})
	s.Route = func(l nexusmods.NXMLink) bool { return l.FileID == 9 }
	s.Receive([]string{
		"nxm://stardewvalley/mods/5/files/9?key=k&expires=1000600&user_id=42",
		"nxm://stardewvalley/mods/5/files/8?key=k&expires=1000600&user_id=42",
	})
	in := s.Inbox()
	if len(in.Arrivals) != 1 || in.Arrivals[0].Link.FileID != 8 {
		t.Fatalf("a routed link became an arrival, or the other did not: %+v", in)
	}
}

func TestAFullQueueKeepsTheArrival(t *testing.T) {
	s := newService(t, &fakeHandler{})
	s.Assigned = make(chan Assignment)
	s.Receive([]string{"nxm://stardewvalley/mods/5/files/9?key=k&expires=1000600&user_id=42"})
	id := s.Inbox().Arrivals[0].ID
	if err := s.Assign(id, "stardew", "p1"); err == nil {
		t.Fatal("assigned into a full queue")
	}
	s.Assigned = make(chan Assignment, 1)
	if err := s.Assign(id, "stardew", "p1"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if len(s.Inbox().Arrivals) != 0 || len(s.Assigned) != 1 {
		t.Error("retried arrival not handed over")
	}
}

func TestReceiveTakesALinkOnceUntilItExpires(t *testing.T) {
	s := newService(t, &fakeHandler{})
	start := s.now()
	link := "nxm://stardewvalley/mods/5/files/9?key=k&expires=99999999999&user_id=42"
	s.Receive([]string{link})
	s.Receive([]string{link})
	if n := len(s.Inbox().Arrivals); n != 1 {
		t.Fatalf("%d arrivals from one link sent twice", n)
	}
	s.now = func() time.Time { return start.Add(duplicateWindow + time.Second) }
	s.Receive([]string{link})
	if n := len(s.Inbox().Arrivals); n != 1 {
		t.Fatalf("an unexpired link was taken again: %d arrivals", n)
	}
	s.now = func() time.Time { return time.Unix(99999999999, 0).Add(time.Second) }
	s.Receive([]string{link})
	if in := s.Inbox(); len(in.Rejections) != 1 || in.Rejections[0].Reason != nexusmods.ReasonExpired {
		t.Fatalf("an expired link sent again was not refused as expired: %+v", in)
	}
}

func TestReceiveQueuesAThunderstoreLink(t *testing.T) {
	source.SetHandleLinks(map[string]bool{"thunderstore": true})
	t.Cleanup(func() { source.SetHandleLinks(nil) })
	s := newService(t, &fakeHandler{})
	if !s.Receive([]string{"ror2mm://v1/install/thunderstore.io/Me/Mod/1.2.3/"}) {
		t.Fatal("the ror2mm link was not taken")
	}
	in := s.Inbox()
	if len(in.Arrivals) != 1 || in.Arrivals[0].Package != "Me-Mod" || in.Arrivals[0].Version != "1.2.3" || !slices.Contains(in.Arrivals[0].Games, "lethal-company") || len(in.Rejections) != 0 {
		t.Fatalf("inbox %+v", in)
	}
	if err := s.Assign(in.Arrivals[0].ID, "riskofrain2", "p1"); err != nil {
		t.Fatal(err)
	}
	if got := <-s.Assigned; got.Package != "Me-Mod" || got.Version != "1.2.3" || got.Game != "riskofrain2" {
		t.Fatalf("assigned %+v", got)
	}
	s.Receive([]string{"ror2mm://v1/install/thunderstore.io/Me/Mod/1.2.3/"})
	s.Receive([]string{"ror2mm://v1/install/thunderstore.io/Me/Mod/1.2.3/"})
	if n := len(s.Inbox().Arrivals); n != 1 {
		t.Fatalf("%d arrivals after clicking an installed link twice more", n)
	}
}

func TestOptInSourceLinksAreEnabledAndReleasedPerSource(t *testing.T) {
	h := &fakeHandler{owner: nxm.Owner{ID: "other.desktop", Name: "Other"}}
	s := newService(t, h)
	t.Cleanup(func() { source.SetHandleLink("thunderstore", false) })
	thunderstoreLinks := func() LinkSource {
		got := s.LinkSources()
		i := slices.IndexFunc(got, func(l LinkSource) bool { return l.ID == "thunderstore" })
		if i < 0 {
			t.Fatalf("no Thunderstore link source in %+v", got)
		}
		return got[i]
	}
	if got := thunderstoreLinks(); got.Scheme != "ror2mm" || got.Handled {
		t.Fatalf("link sources before enabling: %+v", got)
	}
	if err := s.EnableSource("thunderstore"); err != nil {
		t.Fatal(err)
	}
	if got := thunderstoreLinks(); !got.Handled {
		t.Fatalf("link sources after enabling: %+v", got)
	}
	got := s.store.Get()
	if got.ThunderstoreHandleLinks == nil || !*got.ThunderstoreHandleLinks || got.NxmPreviousHandlers["ror2mm"] != "other.desktop" {
		t.Fatalf("after EnableSource: %+v", got)
	}
	if got.NxmHandled || got.NxmPreviousHandlers["nxm"] != "" {
		t.Fatalf("enabling Thunderstore links also took Nexus links: %+v", got)
	}
	if !slices.Contains(source.Schemes(), "ror2mm") {
		t.Fatal("ror2mm is not claimed after enabling it")
	}
	if err := s.DisableSource("thunderstore"); err != nil {
		t.Fatal(err)
	}
	got = s.store.Get()
	if *got.ThunderstoreHandleLinks || got.NxmPreviousHandlers["ror2mm"] != "" {
		t.Fatalf("after DisableSource: %+v", got)
	}
	if last := h.registry[len(h.registry)-1]; last != "release:ror2mm" || slices.Contains(source.Schemes(), "ror2mm") {
		t.Fatalf("registry %q, schemes %v", h.registry, source.Schemes())
	}
}

func TestTakenListsTheAppThatReclaimedLinksAndYieldLeavesThem(t *testing.T) {
	h := &fakeHandler{owner: nxm.Owner{ID: "vortex.desktop", Name: "Vortex"}}
	s := newService(t, h)
	if got, err := s.Taken(); err != nil || len(got) != 0 {
		t.Fatalf("Taken before Mortar handled links: %v, %v", got, err)
	}
	if err := s.Enable(); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Taken(); len(got) != 0 {
		t.Fatalf("Taken while Mortar owns the links: %v", got)
	}
	h.owner = nxm.Owner{ID: "vortex.desktop", Name: "Vortex"}
	if got, err := s.Taken(); err != nil || len(got) != 1 || got[0] != (Takeover{Source: "nexus", Name: "Vortex"}) {
		t.Fatalf("Taken after Vortex re-registered: %v, %v", got, err)
	}
	if err := s.TakeBack(); err != nil || !h.owner.Mine || s.store.Get().NxmPreviousHandlers["nxm"] != "vortex.desktop" {
		t.Fatalf("TakeBack: owner %+v, settings %+v, %v", h.owner, s.store.Get(), err)
	}
	h.owner = nxm.Owner{ID: "vortex.desktop", Name: "Vortex"}
	if err := s.Yield([]string{"nexus"}); err != nil {
		t.Fatal(err)
	}
	if got := s.store.Get(); got.NxmHandled || h.owner.ID != "vortex.desktop" {
		t.Fatalf("after Yield: %+v, owner %+v", got, h.owner)
	}
	if got, _ := s.Taken(); len(got) != 0 {
		t.Fatalf("Taken still asks after Yield: %v", got)
	}
}

func TestClaimLinksTakesOnlyTheSourcesSchemes(t *testing.T) {
	h := &fakeHandler{owner: nxm.Owner{ID: "r2modman", Name: "r2modman"}}
	s := newService(t, h)
	if err := ClaimLinks(s.store, h, "thunderstore"); err != nil {
		t.Fatal(err)
	}
	got := s.store.Get()
	if got.ThunderstoreHandleLinks == nil || !*got.ThunderstoreHandleLinks || got.NxmHandled || got.NxmPreviousHandlers["ror2mm"] != "r2modman" {
		t.Fatalf("after ClaimLinks: %+v", got)
	}
	if err := ClaimLinks(s.store, h, "nexus"); err != nil || !s.store.Get().NxmHandled {
		t.Fatalf("ClaimLinks nexus: %+v, %v", s.store.Get(), err)
	}
	if err := ClaimLinks(s.store, h, "unknown"); err == nil {
		t.Fatal("ClaimLinks took links for a source without a scheme")
	}
}

func TestDisableKeepsAnotherClaimedSchemeRegistered(t *testing.T) {
	h := &fakeHandler{owner: nxm.Owner{ID: "vortex.desktop", Name: "Vortex"}}
	s := newService(t, h)
	source.SetHandleLink("thunderstore", true)
	t.Cleanup(func() { source.SetHandleLink("thunderstore", false) })
	if err := s.Enable(); err != nil {
		t.Fatal(err)
	}
	if err := s.Disable(); err != nil {
		t.Fatal(err)
	}
	if got := h.registry[len(h.registry)-1]; got != "release:nxm" {
		t.Fatalf("registry calls %q", h.registry)
	}
}

func TestACurseForgeLinkWaitsForItsOwnGameAndAnotherGamesGoesBack(t *testing.T) {
	var stardew int
	for _, g := range game.Catalog() {
		for _, src := range g.Sources {
			if g.ID == "stardew" && src.ID == "curseforge" {
				stardew = src.GameID
			}
		}
	}
	if stardew == 0 {
		t.Fatal("the catalog gives Stardew Valley no CurseForge game id")
	}
	h := &fakeHandler{}
	s := newService(t, h)
	if _, err := s.store.Update(func(v *settings.Settings) {
		v.NxmPreviousHandlers = map[string]string{"curseforge": "curseforge.desktop"}
	}); err != nil {
		t.Fatal(err)
	}
	ref, err := gocurseforge.ParseLink("curseforge://install?addonId=309243&fileId=555")
	if err != nil {
		t.Fatal(err)
	}
	s.CurseForgeProject = func(context.Context, int) (curseforge.Project, error) {
		return curseforge.Project{Name: "Content Patcher", GameID: stardew}, nil
	}
	s.receiveCurseForge("curseforge://install?addonId=309243&fileId=555", ref)
	in := s.Inbox()
	if len(in.Arrivals) != 1 || in.Arrivals[0].Name != "Content Patcher" || !slices.Equal(in.Arrivals[0].Games, []string{"stardew"}) {
		t.Fatalf("inbox %+v", in)
	}
	if err := s.Assign(in.Arrivals[0].ID, "stardew", "p1"); err != nil {
		t.Fatal(err)
	}
	if got := <-s.Assigned; got.Source != "curseforge" || got.Package != "309243" || got.File != 555 {
		t.Fatalf("assigned %+v", got)
	}
	s.CurseForgeProject = func(context.Context, int) (curseforge.Project, error) {
		return curseforge.Project{Name: "A WoW addon", GameID: 1}, nil
	}
	s.receiveCurseForge("curseforge://install?addonId=7&fileId=8", curseforge.Ref{Project: 7, File: 8})
	if in := s.Inbox(); len(in.Arrivals) != 0 || len(in.Rejections) != 0 {
		t.Fatalf("another game's link stayed in the inbox: %+v", in)
	}
	if want := "forward:curseforge.desktop:curseforge://install?addonId=7&fileId=8"; !slices.Contains(h.registry, want) {
		t.Fatalf("another game's link was not handed back: %v", h.registry)
	}
	s.CurseForgeProject = func(context.Context, int) (curseforge.Project, error) {
		return curseforge.Project{Name: "Shut", GameID: stardew, Restricted: true}, nil
	}
	s.receiveCurseForge("curseforge://install?addonId=9&fileId=10", curseforge.Ref{Project: 9, File: 10})
	if in := s.Inbox(); len(in.Arrivals) != 0 || len(in.Rejections) != 1 || in.Rejections[0].Reason != nxm.ReasonRestricted || in.Rejections[0].Name != "Shut" {
		t.Fatalf("a mod Mortar may not download was not refused by name: %+v", in)
	}
}

func TestAModDBLinkArrivesUnderTheIDBrowseUses(t *testing.T) {
	s := newService(t, &fakeHandler{})
	ref, err := moddb.ParseLink("vintagestorymodinstall://carryon@1.14.3")
	if err != nil {
		t.Fatal(err)
	}
	s.VSModDBRelease = func(_ context.Context, id, version string) (vsmoddb.Resolved, error) {
		return vsmoddb.Resolved{ID: moddb.ID(890, 4405), Name: "Carry On", Version: version}, nil
	}
	s.receiveVSModDB("", ref)
	in := s.Inbox()
	if len(in.Arrivals) != 1 || in.Arrivals[0].Name != "Carry On" || !slices.Contains(in.Arrivals[0].Games, "vintage-story") {
		t.Fatalf("inbox %+v", in)
	}
	if err := s.Assign(in.Arrivals[0].ID, "vintage-story", "p1"); err != nil {
		t.Fatal(err)
	}
	if got := <-s.Assigned; got.Source != "vsmoddb" || got.Package != "890-4405" || got.Version != "1.14.3" {
		t.Fatalf("assigned %+v", got)
	}
}

func TestAnIgnoredThunderstoreLinkIsTakenAgain(t *testing.T) {
	source.SetHandleLinks(map[string]bool{"thunderstore": true})
	t.Cleanup(func() { source.SetHandleLinks(nil) })
	s := newService(t, &fakeHandler{})
	link := "ror2mm://v1/install/thunderstore.io/Me/Mod/1.2.3/"
	s.Receive([]string{link})
	s.Ignore(s.Inbox().Arrivals[0].ID)
	s.Receive([]string{link})
	if n := len(s.Inbox().Arrivals); n != 1 {
		t.Fatalf("%d arrivals after the ignored link came again", n)
	}
}

func TestAnIgnoredCurseForgeLinkIsTakenAgain(t *testing.T) {
	source.SetHandleLinks(map[string]bool{"curseforge": true})
	t.Cleanup(func() { source.SetHandleLinks(nil) })
	s := newService(t, &fakeHandler{})
	s.CurseForgeProject = func(context.Context, int) (curseforge.Project, error) {
		return curseforge.Project{}, errors.New("offline")
	}
	link := "curseforge://install?addonId=309243&fileId=555"
	for range 2 {
		s.Receive([]string{link})
		var in Inbox
		for deadline := time.Now().Add(5 * time.Second); len(in.Arrivals) == 0; in = s.Inbox() {
			if time.Now().After(deadline) {
				t.Fatal("the link did not arrive")
			}
			time.Sleep(time.Millisecond)
		}
		s.Ignore(in.Arrivals[0].ID)
		// The in-flight guard drops just after the arrival is queued.
		for s.mu.Lock(); len(s.recent) != 0; s.mu.Lock() {
			s.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
		s.mu.Unlock()
	}
}

func TestTakenAndYieldCoverCurseForge(t *testing.T) {
	h := &fakeHandler{owner: nxm.Owner{ID: "other.desktop", Name: "Other"}}
	s := newService(t, h)
	t.Cleanup(func() { source.SetHandleLinks(nil) })
	if err := ClaimLinks(s.store, h, "curseforge"); err != nil {
		t.Fatal(err)
	}
	h.owner = nxm.Owner{ID: "other.desktop", Name: "Other"}
	if got, _ := s.Taken(); len(got) != 1 || got[0].Source != "curseforge" {
		t.Fatalf("Taken: %v", got)
	}
	if err := s.Yield([]string{"curseforge"}); err != nil {
		t.Fatal(err)
	}
	if on := s.store.Get().CurseForgeHandleLinks; on == nil || *on {
		t.Fatalf("after Yield: %v", on)
	}
}

func TestPendingArrivalsAreCapped(t *testing.T) {
	s := newService(t, &fakeHandler{})
	for i := 1; i <= maxArrivals+5; i++ {
		s.Receive([]string{fmt.Sprintf("nxm://stardewvalley/mods/5/files/%d?key=k&expires=99999999999&user_id=42", i)})
	}
	in := s.Inbox().Arrivals
	if len(in) != maxArrivals {
		t.Fatalf("%d arrivals waiting, want %d", len(in), maxArrivals)
	}
	if in[0].Link.FileID != 6 {
		t.Errorf("oldest kept is file %d, want 6", in[0].Link.FileID)
	}
}

func TestPendingRejectionsAreCapped(t *testing.T) {
	s := newService(t, &fakeHandler{})
	for i := 1; i <= maxArrivals+5; i++ {
		s.Receive([]string{fmt.Sprintf("nxm://stardewvalley/mods/5/files/%d?key=k&expires=1000600&user_id=1", i)})
	}
	in := s.Inbox().Rejections
	if len(in) != maxArrivals {
		t.Fatalf("%d rejections waiting, want %d", len(in), maxArrivals)
	}
	if in[0].ID != 6 {
		t.Errorf("oldest kept is id %d, want 6", in[0].ID)
	}
}

func TestRecentLinksAreCapped(t *testing.T) {
	s := newService(t, &fakeHandler{})
	for i := 1; i <= maxArrivals+5; i++ {
		s.Receive([]string{fmt.Sprintf("nxm://stardewvalley/mods/5/files/%d?key=k&expires=99999999999&user_id=42", i)})
	}
	if n := len(s.recent); n != maxArrivals {
		t.Fatalf("%d recent links, want %d", n, maxArrivals)
	}
}

package profile

import (
	"cmp"
	"slices"
	"strings"
)

// NexusLook is what a Nexus page shows of a mod.
type NexusLook struct {
	Picture      string
	Endorsements int
}

func lacksLook(e Entry) bool {
	return e.Source.Kind == KindThunderstore && (e.Source.Picture == "" || e.Source.Category == "")
}

// FillPackageLooks records the icon and category of the game's Thunderstore package entries that lack them, from
// the cached index, so a package added before either was recorded shows both. A profile it changes gets no history
// event, since nothing the player chose changed.
func (s *Store) FillPackageLooks(game string) error {
	if s.PackageLooks == nil {
		return nil
	}
	all, err := s.listOK(game)
	if err != nil {
		return err
	}
	var names []string
	for _, p := range all {
		for _, e := range p.Entries {
			if lacksLook(e) {
				names = append(names, e.Source.Name)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	looks := s.PackageLooks(game, names)
	if len(looks) == 0 {
		return nil
	}
	for _, p := range all {
		if !slices.ContainsFunc(p.Entries, func(e Entry) bool {
			_, ok := looks[strings.ToLower(e.Source.Name)]
			return ok && lacksLook(e)
		}) {
			continue
		}
		s.setHistoryQuiet(p.ID, true)
		_, err := s.update(game, p.ID, func(p *Profile, _ string) error {
			for i := range p.Entries {
				src := &p.Entries[i].Source
				if l, ok := looks[strings.ToLower(src.Name)]; ok && lacksLook(p.Entries[i]) {
					src.Picture, src.Category = cmp.Or(src.Picture, l.Icon), cmp.Or(src.Category, l.Category)
				}
			}
			return nil
		})
		s.setHistoryQuiet(p.ID, false)
		if err != nil {
			return err
		}
	}
	return nil
}

func lacksPicture(e Entry) bool {
	return e.Source.Kind == KindNexus && e.Source.ModID > 0 && e.Source.Picture == ""
}

// FillNexusLooks records the picture and endorsements of the game's Nexus entries that lack them, as one imported
// from another computer does, having never been downloaded here. Like FillPackageLooks it adds no history event.
func (s *Store) FillNexusLooks(game string) error {
	if s.NexusLooks == nil {
		return nil
	}
	all, err := s.listOK(game)
	if err != nil {
		return err
	}
	var ids []int
	for _, p := range all {
		for _, e := range p.Entries {
			if lacksPicture(e) && !slices.Contains(ids, e.Source.ModID) {
				ids = append(ids, e.Source.ModID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	looks := s.NexusLooks(game, ids)
	found := func(e Entry) bool { return lacksPicture(e) && looks[e.Source.ModID].Picture != "" }
	for _, p := range all {
		if !slices.ContainsFunc(p.Entries, found) {
			continue
		}
		s.setHistoryQuiet(p.ID, true)
		_, err := s.update(game, p.ID, func(p *Profile, _ string) error {
			for i := range p.Entries {
				if found(p.Entries[i]) {
					src := &p.Entries[i].Source
					l := looks[src.ModID]
					src.Picture, src.EndorsementCount = l.Picture, cmp.Or(src.EndorsementCount, l.Endorsements)
				}
			}
			return nil
		})
		s.setHistoryQuiet(p.ID, false)
		if err != nil {
			return err
		}
	}
	return nil
}

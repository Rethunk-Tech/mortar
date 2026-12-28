package queue

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/Rethunk-Tech/mortar/internal/profile"
	"github.com/Rethunk-Tech/mortar/internal/source/curseforge"
	"github.com/Rethunk-Tech/mortar/internal/usererr"
)

const (
	// maxBatch is how many mods one batch lookup asks for.
	maxBatch = 100
	// maxDepth bounds a chain of dependencies.
	maxDepth = 16
)

// unresolved is a package item that has no download address yet: never looked up, or dropped to be asked for again.
func unresolved(it *Item) bool { return it.Package != "" && it.URL == "" && it.staged == "" }

// relink drops a direct source's saved address, which the site may have expired, so the next attempt asks again.
func relink(it *Item) {
	it.relinked, it.noOpen = false, false
	if it.Source != "" && it.staged == "" && it.URL != "" {
		it.URL, it.Resolved = "", true
	}
}

// refOf is what to ask the site for an item: the exact file where one is named.
func refOf(it Item) DirectRef {
	if it.PackageFile != 0 {
		return DirectRef{ID: it.Package, Version: strconv.Itoa(it.PackageFile)}
	}
	return DirectRef{ID: it.Package, Version: it.Version}
}

// resolvePackage looks up a package item's download and queues what it depends on.
func (s *Service) resolvePackage(ctx context.Context, it Item) error {
	ctx, cancel := context.WithTimeout(ctx, closureTimeout)
	defer cancel()
	if it.Source == "" {
		return s.resolveThunderstore(ctx, it)
	}
	if s.d.Direct == nil {
		return errors.New("cannot install " + it.Source + " mods here")
	}
	release, err := s.SourceSlot(ctx, it.Source)
	if err != nil {
		return err
	}
	defer release()
	gs := gameSource(it.Game, it.Source)
	if s.d.DirectBatch != nil && !it.noBatch && (it.Source == "curseforge" || it.Source == "modio") {
		if done, err := s.resolveBatch(ctx, it); done || err != nil {
			return err
		}
	}
	ref := refOf(it)
	f, err := s.d.Direct(ctx, it.Source, ref.ID, ref.Version, gs)
	if manual, ok := errors.AsType[*curseforge.NotDistributableError](err); ok {
		return s.handOff(manual, !it.noOpen)
	}
	if err != nil {
		if it.Kind == KindDependency && usererr.KindOf(err) == usererr.NotFound {
			s.mu.Lock()
			if s.unknownRequired == nil {
				s.unknownRequired = map[string]bool{}
			}
			s.unknownRequired[it.Source+":"+it.Package] = true
			s.mu.Unlock()
		}
		return err
	}
	s.applyDirect(it.ID, f)
	return nil
}

// resolveBatch resolves it together with the other waiting mods of its site in one request; done reports whether it
// was among the answers.
func (s *Service) resolveBatch(ctx context.Context, lead Item) (done bool, err error) {
	refs := []DirectRef{refOf(lead)}
	claimed := map[string]string{lead.ID: lead.Package}
	s.mu.Lock()
	for _, it := range s.items {
		if len(refs) == maxBatch {
			break
		}
		if it.ID != lead.ID && it.State == StateQueued && unresolved(it) && !it.noBatch && s.cancels[it.ID] == nil &&
			it.Source == lead.Source && it.Game == lead.Game && !slices.ContainsFunc(refs, func(r DirectRef) bool { return r.ID == it.Package }) {
			claimed[it.ID] = it.Package
			refs = append(refs, refOf(*it))
			it.Resolving = true
			s.cancels[it.ID] = func() {}
		}
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		for id := range claimed {
			if id == lead.ID {
				continue
			}
			delete(s.cancels, id)
			if it := s.find(id); it != nil {
				it.Resolving = false
			}
		}
		s.mu.Unlock()
		s.publish(true)
		s.poke()
	}()
	s.publish(false)
	got, err := s.d.DirectBatch(ctx, lead.Source, refs, gameSource(lead.Game, lead.Source))
	if err != nil {
		return false, err
	}
	for id, pkg := range claimed {
		if f, ok := got[pkg]; ok {
			s.applyDirect(id, f)
			done = done || id == lead.ID
			continue
		}
		s.mu.Lock()
		if it := s.find(id); it != nil {
			it.noBatch = true
		}
		s.mu.Unlock()
	}
	return done, nil
}

// applyDirect fills a waiting item from its site's answer and queues its dependencies.
func (s *Service) applyDirect(id string, f DirectFile) {
	s.mu.Lock()
	it := s.find(id)
	if it == nil || it.State != StateQueued {
		s.mu.Unlock()
		return
	}
	asked := it.Package
	// A dependency named by another id the site answers to (a Vintage Story mod id) is kept under the site's own.
	pkg := cmp.Or(f.ID, asked)
	if it.Kind == KindDependency && slices.ContainsFunc(s.items, func(o *Item) bool {
		return o != it && !finished(o.State) && o.Game == it.Game && o.Profile == it.Profile && o.Source == it.Source && strings.EqualFold(o.Package, pkg)
	}) {
		s.items = slices.DeleteFunc(s.items, func(o *Item) bool { return o == it })
		s.mu.Unlock()
		return
	}
	// A request that named the mod only by its id (the CLI's queue add) takes the site's name for it.
	if it.Name == "" || it.Name == asked {
		it.Name = cmp.Or(f.Name, asked)
	}
	it.Package, it.Version, it.URL, it.SizeKB, it.Digest = pkg, f.Version, f.URL, f.SizeKB, f.Digest
	it.FileName, it.PackageFile, it.Needs = f.FileName, f.FileID, nil
	for _, d := range f.Dependencies {
		it.Needs = append(it.Needs, strings.ToLower(d.ID))
	}
	var deps []Request
	if !it.RootOnly && !it.Resolved && len(it.Chain) < maxDepth {
		chain := append(slices.Clone(it.Chain), strings.ToLower(pkg))
		for _, d := range f.Dependencies {
			if !slices.Contains(chain, strings.ToLower(d.ID)) {
				deps = append(deps, Request{
					Kind: KindDependency, BatchID: it.BatchID, Game: it.Game, Profile: it.Profile,
					Source: it.Source, Package: d.ID, Version: d.Version, chain: chain,
				})
			}
		}
	}
	it.Resolved = true
	s.queueBefore(it, deps)
	s.mu.Unlock()
}

// queueBefore queues each dependency not already waiting ahead of the item that needs it, under the lock.
func (s *Service) queueBefore(it *Item, deps []Request) {
	for _, r := range deps {
		if slices.ContainsFunc(s.items, func(o *Item) bool { return sameDownload(o, r) }) {
			continue
		}
		dep := newItem(r, profile.Source{})
		dep.noOpen = it.noOpen
		s.items = slices.Insert(s.items, slices.Index(s.items, it), dep)
	}
}

// resolveThunderstore looks up a package whose lookup failed when it was added.
func (s *Service) resolveThunderstore(ctx context.Context, it Item) error {
	r := Request{
		Kind: it.Kind, BatchID: it.BatchID, Game: it.Game, Profile: it.Profile, Package: it.Package, Version: it.Version,
		Implicit: it.Implicit, Disabled: it.Disabled, AsIs: it.AsIs,
	}
	list, err := s.expandGroup(ctx, []Request{r}, 0, map[int]bool{})
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.find(it.ID)
	if cur == nil || cur.State != StateQueued {
		return nil
	}
	i := slices.IndexFunc(list, func(q Request) bool { return strings.EqualFold(q.Package, it.Package) })
	if i < 0 {
		return usererr.New(usererr.NotFound, "the package is the mod loader, which the profile already provides")
	}
	root := list[i]
	cur.Package, cur.Version, cur.URL, cur.SizeKB, cur.FileName, cur.Needs = root.Package, root.Version, root.url, root.sizeKB, root.FileName, root.needs
	cur.Picture, cur.Category = cmp.Or(root.picture, cur.Picture), cmp.Or(root.category, cur.Category)
	if cur.Name == "" || cur.Name == it.Package {
		cur.Name = root.Name
	}
	s.queueBefore(cur, slices.Delete(list, i, i+1))
	return nil
}

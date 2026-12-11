package launchsvc

import (
	"log/slog"
	"runtime"
	"time"

	"github.com/Rethunk-Tech/mortar/internal/game"
	"github.com/Rethunk-Tech/mortar/internal/launch"
)

func waitOnChild(direct, vanilla bool) bool {
	return direct || (vanilla && runtime.GOOS != "windows")
}

func (s *Service) armReap(g game.Game) {
	s.mu.Lock()
	if _, ok := s.reaping[keyOf(g)]; !ok {
		s.reaping[keyOf(g)] = make(chan struct{})
	}
	s.mu.Unlock()
}

func (s *Service) clearReap(g game.Game) {
	s.mu.Lock()
	if ch, ok := s.reaping[keyOf(g)]; ok {
		close(ch)
		delete(s.reaping, keyOf(g))
	}
	delete(s.stopping, keyOf(g))
	s.mu.Unlock()
}

func (s *Service) reapArmed(g game.Game) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.reaping[keyOf(g)]
	return ok
}

func (s *Service) waitPID(pid int) (launch.Exit, error) {
	if s.WaitPID != nil {
		return s.WaitPID(pid)
	}
	return launch.WaitPID(pid)
}

func (s *Service) finishWait(g game.Game, x launch.Exit) {
	s.mu.Lock()
	if s.stopping[keyOf(g)] {
		x.Stopped = true
	}
	if sess, ok := s.logs[keyOf(g)]; ok {
		sess.exit = x
		sess.haveExit = true
		s.logs[keyOf(g)] = sess
	}
	s.mu.Unlock()
	cur := s.current(g)
	if cur.State != Running {
		return
	}
	slog.Info("launch: the started process exited", "game", g.ID(), "profile", cur.Profile, "exit", launch.DescribeExit(x))
	s.awaitGone(g)
	s.closed(g, cur, x.Stopped)
}

// awaitGone waits while the install still has game processes after the started one exited. A crashed game lingers
// while Windows writes its report, still holding the loader's files open: ending the run now would fail the purge and
// let the poll take the dying process for a new run.
func (s *Service) awaitGone(g game.Game) {
	for s.current(g).State == Running {
		if ps, err := s.gameProcs(g); err != nil || len(ps) == 0 {
			return
		}
		time.Sleep(pollEvery)
	}
}

// awaitPID waits on the game process a launch Mortar did not start itself (a store relay) and keeps its exit for
// the run. Start refuses while any of the install's game processes run, so the first one seen is this launch's. A
// loader without process names of its own (BepInEx under Doorstop) runs inside the game, so the profile's processes
// cannot be told apart and are not searched.
func (s *Service) awaitPID(g game.Game) {
	s.mu.Lock()
	launched := s.logs[keyOf(g)].buf
	s.mu.Unlock()
	for {
		if !s.current(g).State.Active() {
			return
		}
		if procs, err := s.gameProcs(g); err == nil && len(procs) > 0 {
			x, waitErr := s.waitPID(procs[0].PID)
			if waitErr != nil {
				// A process that cannot be opened (elevated, protected) is still running; the poll closes the run
				// once it is gone.
				return
			}
			s.mu.Lock()
			same := s.logs[keyOf(g)].buf == launched
			s.mu.Unlock()
			// A wait that outlived its run (the poll closed it) must not end the next one.
			if same {
				s.finishWait(g, x)
			}
			return
		}
		time.Sleep(pollEvery)
	}
}

// reapGrace is how long a poll that finds the game gone gives the exit waiter to report how it ended.
var reapGrace = 500 * time.Millisecond

// awaitReap waits up to reapGrace for the exit waiter to finish.
func (s *Service) awaitReap(g game.Game) {
	s.mu.Lock()
	ch, ok := s.reaping[keyOf(g)]
	s.mu.Unlock()
	if !ok {
		return
	}
	t := time.NewTimer(reapGrace)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
	}
}

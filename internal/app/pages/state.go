package pages

import "github.com/egoist/mygo/ui"

// newSignal makes a page's state signal. Pages keep these on their structs so
// the state survives a page being unmounted and made again on navigation.
func newSignal[T comparable](v T) *ui.Signal[T] {
	return ui.NewSignal(v)
}

// ensureOnMount runs fn as the view is made, in a Watch's apply where writes
// belong, so a page can load its editor or start its first fetch without
// writing signals from the view body.
func ensureOnMount(fn func()) {
	ui.Watch(func() bool { return true }, func(_, _ bool) { fn() })
}

// pageState reruns a page's content when the page has new data to show.
// The retained elements last as long as their signals say they should;
// this only remounts the parts whose structure changed (a loaded list, a
// status line, a tree).
type pageState struct {
	rev *ui.Signal[int]
}

func newPageState() pageState {
	return pageState{rev: newSignal(0)}
}

func (s *pageState) bump() {
	if s.rev == nil {
		s.rev = newSignal(0)
	}
	s.rev.Update(func(v int) int { return v + 1 })
}

func (s *pageState) content(fn func()) {
	if s.rev == nil {
		s.rev = newSignal(0)
	}
	ui.Dynamic(func() {
		s.rev.Get()
		fn()
	})
}

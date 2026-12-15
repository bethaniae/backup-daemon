package lib

import (
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/bethaniae/backup-daemon/internal/crashlog"
)

// UiHost is the shell surface the pages need: the window, a way to marshal
// updates to the main thread, and the native file dialogs.
type UiHost struct {
	win *mygo.Window
	// ctx is the window's UI context, kept for headless view tests where
	// there is no window to marshal updates through.
	ctx *ui.Context
	// mu serializes updates when there is no window (headless view tests).
	mu sync.Mutex
	// ChooseFolderFn and ChooseSaveFn override the native dialogs in tests.
	ChooseFolderFn func(title, initial string) (string, error)
	ChooseSaveFn   func(title, initial string) (string, error)
}

// Window returns the current window, which may be nil before startup or in
// tests.
func (h *UiHost) Window() *mygo.Window { return h.win }

func (h *UiHost) SetWindow(win *mygo.Window) { h.win = win }

// CaptureContext remembers the UI context of a test's view, so a goroutine's
// update is posted to the test's frame rather than writing signals on the
// goroutine. A window's updates always go through Window.Update.
func (h *UiHost) CaptureContext(ctx *ui.Context) {
	h.mu.Lock()
	h.ctx = ctx
	h.mu.Unlock()
}

// Update marshals a UI mutation to the main thread. When no window exists
// (headless view tests) it posts to the tester's context, or runs inline
// when a test never made a view.
func (h *UiHost) Update(fn func()) {
	if h.win != nil {
		h.win.Update(fn)
		return
	}
	h.mu.Lock()
	ctx := h.ctx
	h.mu.Unlock()
	if ctx != nil {
		ctx.Post(fn)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	fn()
}

// Redraw asks the window to repaint.
func (h *UiHost) Redraw() {
	if h.win != nil {
		h.win.Update(func() {})
	}
}

// ChooseFolder opens the native folder picker and returns "" when cancelled.
// ChooseFolderFn, when set, overrides it (used by tests).
func (h *UiHost) ChooseFolder(title, initial string) (string, error) {
	if h.ChooseFolderFn != nil {
		return h.ChooseFolderFn(title, initial)
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:            h.win,
		Title:             title,
		DefaultPath:       initial,
		Directory:         true,
		CreateDirectories: true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// ChooseSave opens the native save dialog and returns "" when cancelled.
// ChooseSaveFn, when set, overrides it (used by tests).
func (h *UiHost) ChooseSave(title, initial string) (string, error) {
	if h.ChooseSaveFn != nil {
		return h.ChooseSaveFn(title, initial)
	}
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      h.win,
		Title:       title,
		DefaultPath: initial,
	})
}

// ChooseFile opens the native file picker and returns "" when cancelled.
func (h *UiHost) ChooseFile(title, initial string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      h.win,
		Title:       title,
		DefaultPath: initial,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// PickFolder opens the folder picker off the main thread and applies the
// choice on it.
func (h *UiHost) PickFolder(title, initial string, apply func(string)) {
	crashlog.Go(func() {
		path, err := h.ChooseFolder(title, initial)
		if err != nil || path == "" {
			return
		}
		h.Update(func() { apply(path) })
	})
}

// PickFile opens the file picker off the main thread and applies the choice
// on it.
func (h *UiHost) PickFile(title, initial string, apply func(string)) {
	crashlog.Go(func() {
		path, err := h.ChooseFile(title, initial)
		if err != nil || path == "" {
			return
		}
		h.Update(func() { apply(path) })
	})
}

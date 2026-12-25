package main

import "sync"

// uiBridge connects the engine and control server with the optional UI
// (window, tray, notifications). It is safe for concurrent use.
type uiBridge struct {
	mu       sync.Mutex
	showFn   func()
	notifyFn func(title, body string)
	quitFn   func()
}

func (b *uiBridge) setUI(show func(), notify func(title, body string)) {
	b.mu.Lock()
	b.showFn = show
	b.notifyFn = notify
	b.mu.Unlock()
}

func (b *uiBridge) setQuit(quit func()) {
	b.mu.Lock()
	b.quitFn = quit
	b.mu.Unlock()
}

func (b *uiBridge) clearUI() {
	b.mu.Lock()
	b.showFn = nil
	b.notifyFn = nil
	b.quitFn = nil
	b.mu.Unlock()
}

// requestShow asks the running UI to show its window. It returns false when
// no UI is running.
func (b *uiBridge) requestShow() bool {
	b.mu.Lock()
	show := b.showFn
	b.mu.Unlock()
	if show == nil {
		return false
	}
	show()
	return true
}

func (b *uiBridge) notify(title, body string) {
	b.mu.Lock()
	fn := b.notifyFn
	b.mu.Unlock()
	if fn != nil {
		fn(title, body)
	}
}

// quitUI asks the UI event loop to exit. It is called when the engine stops
// (for example via `--stop` or the tray menu).
func (b *uiBridge) quitUI() {
	b.mu.Lock()
	fn := b.quitFn
	b.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (b *uiBridge) uiActive() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.showFn != nil
}

package platform

// AccessChanged tells what kept something from the Studio's own ACTIVATE
// access (OnAccessChanged) that the CLI's location or the chosen context
// moved.
func (p *Platform) AccessChanged() {
	p.accessMu.Lock()
	hooks := append([]func(){}, p.accessHooks...)
	p.accessMu.Unlock()
	for _, h := range hooks {
		h()
	}
}

// OnAccessChanged is told whenever the Studio's own ACTIVATE access
// changes (the pw CLI signed in or out, a context or key chosen), so what
// was kept from it is asked again.
func (p *Platform) OnAccessChanged(fn func()) {
	p.accessMu.Lock()
	p.accessHooks = append(p.accessHooks, fn)
	p.accessMu.Unlock()
}

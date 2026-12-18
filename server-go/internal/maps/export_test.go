package maps

// ResetForTests forgets every map's state.
func (m *Module) ResetForTests() {
	m.stopTimers()
	m.mu.Lock()
	m.states = map[string]*state{}
	m.neighbors = map[string]*neighborCache{}
	m.mu.Unlock()
}

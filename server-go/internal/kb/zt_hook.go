package kb

// ZTReadHook sets readHook, for tests here and in other packages.
func (t *Tags) ZTReadHook(f func()) { t.readHook.Store(&f) }
